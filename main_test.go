package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
	"github.com/antresol-app/antresol/addonkit"
)

const profile = `{"id":1,"uid":"u1","name":"Anna","lang":"en"}`

// instance is the addon as a server runs it, over a fake core and a script for
// the download tool.
type instance struct {
	t      *testing.T
	env    addonkit.Env
	cfg    config
	movies string // the server's movies folder
	mark   string // the script writes here the id of the process asked about a video
	cancel context.CancelFunc
	ended  chan error
}

func newInstance(t *testing.T) *instance {
	t.Helper()
	t.Setenv(addonkit.UserKeyEnv, "")
	movies := t.TempDir()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/info"):
			addonkit.WriteJSON(w, 200, addonkit.Info{LibraryRoots: addonkit.LibraryRoots{Movies: movies}})
		case strings.Contains(r.URL.Path, "/library/refs/"):
			addonkit.WriteJSON(w, 200, []addonkit.RefFile{})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(core.Close)

	bin := t.TempDir()
	mark := filepath.Join(bin, "asked")
	script := filepath.Join(bin, "yt-dlp")
	// a question about a video is never answered
	write(t, script, "#!/bin/sh\ncase \"$*\" in\n*--version*) echo 2026.01.01 ;;\n"+
		"*--dump-single-json*) echo $$ >'"+mark+"'; exec sleep 60 ;;\nesac\n")
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	return &instance{
		t:      t,
		env:    addonkit.Env{ID: "weblink", DataDir: t.TempDir(), Socket: socket(t), CoreURL: core.URL, Locale: "en"},
		cfg:    config{Tool: script, Deno: filepath.Join(bin, "deno")},
		movies: movies,
		mark:   mark,
	}
}

// socket is a path short enough for a Unix socket (104 bytes on macOS).
func socket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "wl")
	if err == nil && len(dir) > 90 {
		os.Remove(dir)
		dir, err = os.MkdirTemp("/tmp", "wl")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}

func (i *instance) start() {
	ctx, cancel := context.WithCancel(context.Background())
	i.cancel, i.ended = cancel, make(chan error, 1)
	go func(ended chan<- error) { ended <- serve(ctx, i.env, i.cfg) }(i.ended)
	i.t.Cleanup(i.stop)
}

// stop ends the addon as SIGTERM does; it is called again at the test's end.
func (i *instance) stop() {
	if i.ended == nil {
		return
	}
	i.cancel()
	select {
	case err := <-i.ended:
		if err != nil {
			i.t.Errorf("serve: %v", err)
		}
	case <-time.After(stopWithin + 2*time.Second):
		i.t.Error("the addon did not stop")
	}
	i.ended = nil
}

// get asks the addon over its socket; status 0 while it does not listen.
func (i *instance) get(path string) (status int, body string) {
	return i.ask(http.MethodGet, profile, path, "")
}

// post sends data to the addon as the profile of this user header.
func (i *instance) post(user, path, data string) (status int, body string) {
	return i.ask(http.MethodPost, user, path, data)
}

func (i *instance) ask(method, user, path, data string) (status int, body string) {
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", i.env.Socket)
		},
	}}
	req, err := http.NewRequest(method, "http://addon"+path, strings.NewReader(data))
	if err != nil {
		i.t.Error(err)
		return 0, ""
	}
	req.Header.Set(addonkit.UserHeader, user)
	res, err := client.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, strings.TrimSpace(string(b))
}

func (i *instance) health() string {
	_, body := i.get("/health")
	return body
}

func (i *instance) data(name string) string { return filepath.Join(i.env.DataDir, name) }

const (
	starting = `{"ok":true,"ready":false}`
	started  = `{"ok":true,"ready":true}`
)

func TestStartWaitsForOldInstance(t *testing.T) {
	i := newInstance(t)
	// the old instance: it holds the lock, and these files are its own
	lock, err := queue.Lock(context.Background(), i.data("queue.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	// reading this as a queue would put it aside
	write(t, i.data("queue.json"), "of the old instance")
	write(t, i.data("tmp/in-use"), "x")

	i.start()
	eventually(t, "health", func() bool { return i.health() == starting })
	time.Sleep(300 * time.Millisecond)
	if got := i.health(); got != starting {
		t.Errorf("health %s", got)
	}
	if status, body := i.get("/api/me"); status != 503 || body != `{"error":"The addon is starting"}` {
		t.Errorf("the API answers %d %s", status, body)
	}
	// the profile's language wins over the server's (English here)
	if status, body := i.ask(http.MethodGet, `{"id":1,"uid":"u1","name":"Anna","lang":"ru"}`, "/api/me", ""); status != 503 || body != `{"error":"Расширение запускается"}` {
		t.Errorf("the API answers a Russian profile %d %s", status, body)
	}
	if b, err := os.ReadFile(i.data("queue.json")); err != nil || string(b) != "of the old instance" {
		t.Errorf("queue.json holds %q, %v", b, err)
	}
	for _, name := range []string{"queue.json.bad", "download.lock", "tools"} {
		wantGone(t, i.data(name))
	}
	if _, err := os.Stat(i.data("tmp/in-use")); err != nil {
		t.Error(err)
	}

	lock.Close() // the old instance is gone
	eventually(t, "ready", func() bool { return i.health() == started })
	if _, err := os.Stat(i.data("queue.json.bad")); err != nil {
		t.Error(err)
	}
	wantGone(t, i.data("tmp/in-use"))
	if status, body := i.get("/api/me"); status != 200 || body != `{"allowed":true}` {
		t.Errorf("the API answers %d %s", status, body)
	}
	// the tool's updates have started
	eventually(t, "the copy of the tool", func() bool {
		_, err := os.Stat(i.data("tools/yt-dlp"))
		return err == nil
	})
	// the lock is held as long as the addon runs
	held := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		f, err := queue.Lock(ctx, i.data("queue.lock"))
		if err == nil {
			f.Close()
		}
		return errors.Is(err, context.DeadlineExceeded)
	}
	if !held() {
		t.Error("the lock is free while the addon runs")
	}
	i.stop()
	if held() {
		t.Error("the lock is held after the stop")
	}
}

func TestStopWhileWaiting(t *testing.T) {
	i := newInstance(t)
	lock, err := queue.Lock(context.Background(), i.data("queue.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	i.start()
	eventually(t, "health", func() bool { return i.health() == starting })
	begun := time.Now()
	i.stop()
	if took := time.Since(begun); took > time.Second {
		t.Errorf("the stop took %s", took)
	}
	wantGone(t, i.data("queue.json"))
}

func TestStopEndsLookups(t *testing.T) {
	i := newInstance(t)
	i.start()
	eventually(t, "ready", func() bool { return i.health() == started })
	answered := make(chan int, 1)
	go func() {
		status, _ := i.get("/api/lookup?q=youtu.be/aaaaaaaaaaa")
		answered <- status
	}()
	pid := 0
	eventually(t, "the question", func() bool {
		b, _ := os.ReadFile(i.mark)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return pid > 0
	})
	begun := time.Now()
	i.stop()
	if took := time.Since(begun); took > 4*time.Second {
		t.Errorf("the stop took %s", took)
	}
	// nothing of the tool is left when the addon is gone
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the tool still runs: %v", err)
	}
	if status := <-answered; status != 502 {
		t.Errorf("the request got %d", status)
	}
}

// The genre is in the server's language, whatever the profile that asks reads.
func TestGenreInServerLanguage(t *testing.T) {
	i := newInstance(t)
	// an empty movies folder is taken for a disk that is not mounted
	write(t, filepath.Join(i.movies, "film.mkv"), "x")
	write(t, i.cfg.Tool, "#!/bin/sh\ncase \"$*\" in\n*--version*) echo 2026.01.01 ;;\n"+
		"*--dump-single-json*) echo '{\"id\":\"aaaaaaaaaaa\",\"title\":\"T\",\"formats\":[{\"format_id\":\"22\","+
		"\"vcodec\":\"avc1.64\",\"acodec\":\"mp4a.40.2\",\"width\":1280,\"height\":720}]}' ;;\n"+
		"*--progress-template*) echo x >video.mp4 ;;\nesac\n")
	i.env.Locale = "en"
	i.start()
	eventually(t, "ready", func() bool { return i.health() == started })
	russian := `{"id":1,"uid":"u1","name":"Anna","lang":"ru"}`
	if status, body := i.post(russian, "/api/download", `{"ref":"q:aaaaaaaaaaa:720"}`); status != 200 {
		t.Fatalf("download: %d %s", status, body)
	}
	var nfo []byte
	eventually(t, "the video in the library", func() bool {
		nfo, _ = os.ReadFile(filepath.Join(i.movies, "Weblink", "T [aaaaaaaaaaa]", "T [aaaaaaaaaaa].nfo"))
		return nfo != nil
	})
	if !strings.Contains(string(nfo), "<genre>From a link</genre>") {
		t.Errorf("the .nfo:\n%s", nfo)
	}
}

func TestServeFails(t *testing.T) {
	i := newInstance(t)
	i.env.Socket = filepath.Join(i.env.DataDir, "no", "such", "folder")
	if err := serve(context.Background(), i.env, i.cfg); err == nil {
		t.Error("no error without a socket")
	}
}

// silentCore fails the first questions about the server.
type silentCore struct {
	asked  atomic.Int32
	failed int32
}

func (c *silentCore) Info(context.Context) (addonkit.Info, error) {
	if c.asked.Add(1) <= c.failed {
		return addonkit.Info{}, errors.New("not yet")
	}
	return addonkit.Info{FFmpeg: "/server/ffmpeg"}, nil
}

func TestFFmpeg(t *testing.T) {
	ctx := context.Background()
	core := &silentCore{}
	if got := ffmpeg(ctx, core, "/set/ffmpeg")(); got != "/set/ffmpeg" || core.asked.Load() != 0 {
		t.Errorf("%q, the server asked %d times", got, core.asked.Load())
	}
	// asked at once, and the answer is kept
	path := ffmpeg(ctx, core, "")
	if n := core.asked.Load(); n != 1 {
		t.Errorf("asked %d times at the start", n)
	}
	if got := []string{path(), path()}; !slices.Equal(got, []string{"/server/ffmpeg", "/server/ffmpeg"}) ||
		core.asked.Load() != 1 {
		t.Errorf("%q, asked %d times", got, core.asked.Load())
	}
	// while there is no answer, whoever wants the path asks again
	core = &silentCore{failed: 3}
	path = ffmpeg(ctx, core, "")
	got := []string{path(), path(), path(), path()}
	if want := []string{"", "", "/server/ffmpeg", "/server/ffmpeg"}; !slices.Equal(got, want) || core.asked.Load() != 4 {
		t.Errorf("%q, want %q; asked %d times", got, want, core.asked.Load())
	}
}

func TestConfig(t *testing.T) {
	env := addonkit.Env{ID: "weblink"}
	for _, name := range []string{"YTDLP", "DENO", "FFMPEG"} {
		t.Setenv("ANTRESOL_WEBLINK_"+name, "")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig(env)
	want := config{Tool: filepath.Join(filepath.Dir(exe), "yt-dlp"), Deno: filepath.Join(filepath.Dir(exe), "deno")}
	if err != nil || got != want {
		t.Errorf("%+v, %v, want %+v", got, err, want)
	}

	dir := t.TempDir()
	write(t, filepath.Join(dir, "my-ffmpeg"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(dir, "my-ffmpeg"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Chdir(dir)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTRESOL_WEBLINK_YTDLP", "/opt/yt-dlp")
	// a download runs in a folder of its own: the paths are absolute
	t.Setenv("ANTRESOL_WEBLINK_DENO", "./tools/deno")
	t.Setenv("ANTRESOL_WEBLINK_FFMPEG", "my-ffmpeg")
	got, err = loadConfig(env)
	want = config{Tool: "/opt/yt-dlp", Deno: filepath.Join(cwd, "tools/deno"), FFmpeg: filepath.Join(dir, "my-ffmpeg")}
	if err != nil || got != want {
		t.Errorf("%+v, %v, want %+v", got, err, want)
	}
}

// eventually waits for ok.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func wantGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is there (%v)", path, err)
	}
}
