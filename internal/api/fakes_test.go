package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

const (
	id1 = "aaaaaaaaaaa"
	id2 = "bbbbbbbbbbb"
	id3 = "ccccccccccc"
)

// the profiles that ask
var (
	anna    = addonkit.User{ID: 7, UID: "u-anna", Name: "Anna", Lang: "ru"}
	bob     = addonkit.User{ID: 8, UID: "u-bob", Name: "Bob", Lang: "en"}
	admin   = addonkit.User{ID: 1, UID: "u-admin", Name: "Root", Lang: "ru", IsAdmin: true}
	kid     = addonkit.User{ID: 9, UID: "u-kid", Name: "Kid", Lang: "ru", IsKid: true, MaxRating: "12+"}
	limited = addonkit.User{ID: 10, UID: "u-teen", Name: "Teen", Lang: "en", MaxRating: "16+"}
)

// fakeCore is the server: its library references and items, and its images.
type fakeCore struct {
	mu      sync.Mutex
	root    string
	refs    map[string]int64
	refsErr error
	items   map[int64]string // titles
	// images are the addresses asked to be cached; imageErr refuses some.
	images   []string
	imageErr func(url string) error
	// importing runs before an import is answered.
	importing func(ctx context.Context)
	// refsWait and imageWait hold a question back; their error is the answer.
	refsWait, imageWait func(ctx context.Context) error
}

func (c *fakeCore) Info(context.Context) (addonkit.Info, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return addonkit.Info{LibraryRoots: addonkit.LibraryRoots{Movies: c.root}}, nil
}

// held waits as wait says, if there is anything to wait for.
func held(ctx context.Context, wait func(context.Context) error) error {
	if wait == nil {
		return nil
	}
	return wait(ctx)
}

// untilGivenUp never answers: it waits for whoever asks to give up.
func untilGivenUp(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(3 * time.Second):
		return errors.New("nobody gave up")
	}
}

func (c *fakeCore) RefFiles(ctx context.Context, ref string) ([]addonkit.RefFile, error) {
	if err := held(ctx, c.refsWait); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refsErr != nil {
		return nil, c.refsErr
	}
	if item := c.refs[ref]; item > 0 {
		return []addonkit.RefFile{{FileID: 1, ItemID: item}}, nil
	}
	return nil, nil
}

// have puts the video into the library as the item with this title.
func (c *fakeCore) have(id string, item int64, title string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refs[queue.Ref(id)] = item
	c.items[item] = title
}

func (c *fakeCore) failRefs(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refsErr = err
}

func (c *fakeCore) Import(ctx context.Context, paths []string, ref string, _ int64) (addonkit.ImportResult, error) {
	c.mu.Lock()
	hook := c.importing
	c.mu.Unlock()
	if hook != nil {
		hook(ctx)
	}
	if err := ctx.Err(); err != nil {
		return addonkit.ImportResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refs[ref] = 55
	return addonkit.ImportResult{Files: []addonkit.ImportedFile{{Path: paths[0], FileID: 1, ItemID: 55}}}, nil
}

func (c *fakeCore) Event(context.Context, string, any) error { return nil }

func (c *fakeCore) Item(_ context.Context, id int64) (addonkit.Item, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	title, ok := c.items[id]
	if !ok {
		return addonkit.Item{}, &addonkit.APIError{Status: http.StatusNotFound, Message: "no item"}
	}
	return addonkit.Item{ID: id, Title: title}, nil
}

// CacheImage names the picture after the end of its address.
func (c *fakeCore) CacheImage(ctx context.Context, url string) (string, error) {
	if err := held(ctx, c.imageWait); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.images = append(c.images, url)
	if c.imageErr != nil {
		if err := c.imageErr(url); err != nil {
			return "", err
		}
	}
	parts := strings.Split(url, "/")
	return parts[len(parts)-2] + "-" + parts[len(parts)-1], nil
}

func (c *fakeCore) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.images)
}

// fakeVideos knows every video, in 1080p and 720p, and counts the questions.
type fakeVideos struct {
	mu    sync.Mutex
	calls []string
	get   func(id string) (*video.Info, error)
	// wait holds a question back; its error is the answer.
	wait func(ctx context.Context) error
}

func (v *fakeVideos) Get(ctx context.Context, id string) (*video.Info, error) {
	if err := held(ctx, v.wait); err != nil {
		return nil, err
	}
	v.mu.Lock()
	v.calls = append(v.calls, id)
	get := v.get
	v.mu.Unlock()
	if get != nil {
		return get(id)
	}
	return info(id, 1080, 720), nil
}

func (v *fakeVideos) Forget(string) {}

func (v *fakeVideos) answer(get func(id string) (*video.Info, error)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.get = get
}

// fail makes every question fail with the downloader's code.
func (v *fakeVideos) fail(code downloader.Code) {
	v.answer(func(string) (*video.Info, error) { return nil, &downloader.Error{Code: code, Line: "ERROR: detail"} })
}

func (v *fakeVideos) asked() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.calls)
}

// info is a video of 212 s: each picture 200 MiB, the sound 40 MiB.
func info(id string, heights ...int) *video.Info {
	in := &video.Info{
		ID: id, Title: "Title " + id, Channel: "Channel", Duration: 212,
		Formats: []video.Format{{ID: "140", VCodec: "none", ACodec: "mp4a.40.2", Filesize: 40 << 20}},
	}
	for _, h := range heights {
		in.Formats = append(in.Formats, video.Format{
			ID: "v", VCodec: "avc1.64", ACodec: "none", Width: float64(h * 16 / 9), Height: float64(h),
			Filesize: 200 << 20,
		})
	}
	return in
}

// fakeTool downloads: by default a video appears at once.
type fakeTool struct {
	download func(ctx context.Context, r downloader.DownloadRequest, on func(downloader.Progress)) error
	// ffmpeg runs when the video is about to be put together.
	ffmpeg func()
}

func (f *fakeTool) Download(ctx context.Context, r downloader.DownloadRequest, on func(downloader.Progress)) error {
	if f.download != nil {
		if err := f.download(ctx, r, on); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(r.Dir, "video.mp4"), []byte("video"), 0o644)
}

func (f *fakeTool) FFmpegCommand() func(context.Context, ...string) *exec.Cmd {
	if f.ffmpeg != nil {
		f.ffmpeg()
	}
	return nil
}

// env is the API over a real queue whose surroundings are fakes. The queue does
// nothing until run is called.
type env struct {
	t      *testing.T
	core   *fakeCore
	videos *fakeVideos
	tool   *fakeTool
	q      *queue.Queue
	h      http.Handler
}

// newEnv opens a queue that an earlier run left with these jobs.
func newEnv(t *testing.T, jobs ...queue.Job) *env {
	t.Helper()
	t.Setenv(addonkit.UserKeyEnv, "")
	dir := t.TempDir()
	if len(jobs) > 0 {
		b, err := json.Marshal(map[string]any{"version": 1, "jobs": jobs})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "queue.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{
		t:      t,
		core:   &fakeCore{root: t.TempDir(), refs: map[string]int64{}, items: map[int64]string{}},
		videos: &fakeVideos{},
		tool:   &fakeTool{},
	}
	// a movies folder holds something: an empty one passes for a missing disk
	if err := os.WriteFile(filepath.Join(e.core.root, "a film.mkv"), []byte("film"), 0o644); err != nil {
		t.Fatal(err)
	}
	q, err := queue.Open(dir, queue.Deps{
		Core: e.core, Tool: e.tool, Videos: e.videos,
		Free:    func(string) (int64, error) { return 1 << 50, nil },
		Backoff: []time.Duration{time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.q = q
	e.h = New(Deps{Queue: q, Videos: e.videos, Core: e.core, Locale: "en"})
	return e
}

// run starts the queue's worker until the test ends.
func (e *env) run() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.q.Run(ctx)
	}()
	e.t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			e.t.Error("the worker did not stop")
		}
	})
}

// job is a saved job of the video, owned by u.
func job(id string, u addonkit.User, state queue.State) queue.Job {
	j := queue.Job{
		VideoID: id, Title: "Saved " + id, Channel: "Saver", DurationSec: 61, Image: "img-" + id, Height: 720,
		OwnerID: u.ID, OwnerUID: u.UID, OwnerName: u.Name, Lang: u.Lang, State: state,
		CreatedAt: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), UpdatedAt: time.Now(),
	}
	switch state {
	case queue.StateDone:
		j.LibraryItemID, j.Fraction = 42, 1
	case queue.StateError:
		j.ErrorCode = downloader.CodeStalled
	}
	return j
}

// within serves the same API with this long to answer a request.
func (e *env) within(d time.Duration) {
	e.h = newHandler(Deps{Queue: e.q, Videos: e.videos, Core: e.core, Locale: "en"}, d)
}

// send asks the API as u (nil: nobody).
func (e *env) send(u *addonkit.User, method, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, e.request(u, method, target, body))
	return w
}

// request is what send sends.
func (e *env) request(u *addonkit.User, method, target, body string) *http.Request {
	e.t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	if u != nil {
		b, err := json.Marshal(u)
		if err != nil {
			e.t.Fatal(err)
		}
		r.Header.Set(addonkit.UserHeader, string(b))
	}
	return r
}

func (e *env) get(u addonkit.User, target string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.send(&u, http.MethodGet, target, "")
}

func (e *env) post(u addonkit.User, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.send(&u, http.MethodPost, target, body)
}

// wantBody checks the status and the exact JSON of an answer.
func wantBody(t *testing.T, w *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	got := strings.TrimSpace(w.Body.String())
	if w.Code != status || got != want {
		t.Errorf("answer %d %s\nwant   %d %s", w.Code, got, status, want)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q", ct)
	}
}

// decode reads a 200 answer.
func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if w.Code != http.StatusOK {
		t.Fatalf("answer %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return v
}

// eventually waits for ok.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

var errCore = errors.New("the server does not answer")
