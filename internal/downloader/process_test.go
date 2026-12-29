package downloader

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// script is a Tool whose binary is a shell script of body, really run.
func script(t *testing.T, body string) *Tool {
	t.Helper()
	tool := newTool(t, nil)
	executable(t, tool.Bundled, body)
	return tool
}

func download(ctx context.Context, tool *Tool, dir string, on func(Progress)) error {
	return tool.Download(ctx, DownloadRequest{ID: testID, Selector: "b", Dir: dir}, on)
}

// pidIn waits for the script to write a process id into file.
func pidIn(t *testing.T, file string) int {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		b, _ := os.ReadFile(file)
		if s, ok := strings.CutSuffix(string(b), "\n"); ok {
			pid, err := strconv.Atoi(s)
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
	}
	t.Fatalf("no pid in %s", file)
	return 0
}

// wantGone fails when the process pid is still there after a moment (a killed
// orphan stays until the system has reaped it).
func wantGone(t *testing.T, pid int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("process %d is still running", pid)
}

func TestChildEnv(t *testing.T) {
	allowed := map[string]string{
		"PATH": os.Getenv("PATH"), "HOME": "/home/x", "USER": "x", "LOGNAME": "x", "TZ": "UTC", "ZONEINFO": "/z",
		"LANG": "ru_RU.UTF-8", "LANGUAGE": "ru", "LC_ALL": "C", "LC_CTYPE": "C", "LD_LIBRARY_PATH": "/l", "SSL_CERT_FILE": "/c", "SSL_CERT_DIR": "/d",
		"HTTP_PROXY": "http://p", "HTTPS_PROXY": "http://p", "NO_PROXY": "a", "ALL_PROXY": "socks5://p",
		"http_proxy": "http://q", "https_proxy": "http://q", "no_proxy": "b", "all_proxy": "socks5://q",
	}
	dir := t.TempDir() // before TMPDIR is changed
	var envs [][]string
	tool := newTool(t, func(cmd *exec.Cmd) error {
		envs = append(envs, cmd.Env)
		if slices.Contains(cmd.Args, "--dump-single-json") {
			io.WriteString(cmd.Stdout, `{"id":"`+testID+`"}`)
		} else if slices.Contains(cmd.Args, "--version") {
			io.WriteString(cmd.Stdout, "2026.11.23\n")
		}
		return nil
	})
	for name, value := range allowed {
		t.Setenv(name, value)
	}
	for _, name := range []string{"ANTRESOL_ADDON_TOKEN", "ANTRESOL_ADDON_USER_KEY", "VAULT_X", "ANTRESOL_WEBLINK_X",
		"PYTHONPATH", "LD_PRELOAD", "NODE_OPTIONS", "TMPDIR", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "DENO_DIR"} {
		t.Setenv(name, "secret")
	}

	if _, err := tool.Info(context.Background(), testID); err != nil {
		t.Fatal(err)
	}
	if err := download(context.Background(), tool, dir, nil); err != nil {
		t.Fatal(err)
	}
	tool.Update(context.Background()) // the updated copy is code from the net
	if len(envs) < 5 {
		t.Fatalf("%d commands", len(envs))
	}

	own := map[string]string{
		"TMPDIR": tool.TmpDir, "XDG_CACHE_HOME": tool.CacheDir,
		"DENO_DIR": tool.CacheDir + "/deno", "DENO_NO_UPDATE_CHECK": "1",
	}
	for _, env := range envs {
		got := map[string]string{}
		for _, kv := range env {
			name, value, _ := strings.Cut(kv, "=")
			if _, twice := got[name]; twice {
				t.Errorf("%s twice", name)
			}
			got[name] = value
			if _, ok := allowed[name]; !ok && own[name] == "" && !strings.HasPrefix(name, "LC_") {
				t.Errorf("the child gets %s", name)
			}
		}
		for _, want := range []map[string]string{allowed, own} {
			for name, value := range want {
				if got[name] != value {
					t.Errorf("%s=%q, want %q", name, got[name], value)
				}
			}
		}
	}
	if st, err := os.Stat(tool.TmpDir); err != nil || !st.IsDir() {
		t.Errorf("no temp folder: %v", err)
	}
}

func TestChildEnvLocale(t *testing.T) {
	langs := func(t *testing.T) []string {
		var out []string
		tool := newTool(t, func(cmd *exec.Cmd) error {
			for _, kv := range cmd.Env {
				if strings.HasPrefix(kv, "LANG=") {
					out = append(out, kv)
				}
			}
			return nil
		})
		if err := download(context.Background(), tool, t.TempDir(), nil); err != nil {
			t.Fatal(err)
		}
		return out
	}
	unset := func(t *testing.T, names ...string) {
		for _, name := range names {
			t.Setenv(name, "") // restored after the test
			os.Unsetenv(name)
		}
	}
	t.Run("neither", func(t *testing.T) {
		unset(t, "LANG", "LC_ALL")
		if got := langs(t); !slices.Equal(got, []string{"LANG=C.UTF-8"}) {
			t.Errorf("%q", got)
		}
	})
	t.Run("empty", func(t *testing.T) {
		t.Setenv("LANG", "")
		t.Setenv("LC_ALL", "")
		if got := langs(t); !slices.Equal(got, []string{"LANG=C.UTF-8"}) {
			t.Errorf("%q", got)
		}
	})
	t.Run("LC_ALL", func(t *testing.T) {
		unset(t, "LANG")
		t.Setenv("LC_ALL", "ru_RU.UTF-8")
		if got := langs(t); len(got) != 0 {
			t.Errorf("%q", got)
		}
	})
	t.Run("LANG", func(t *testing.T) {
		unset(t, "LC_ALL")
		t.Setenv("LANG", "ru_RU.UTF-8")
		if got := langs(t); !slices.Equal(got, []string{"LANG=ru_RU.UTF-8"}) {
			t.Errorf("%q", got)
		}
	})
}

func TestDownloadLowPriority(t *testing.T) {
	var calls [][]string
	tool := newTool(t, func(cmd *exec.Cmd) error {
		calls = append(calls, cmd.Args)
		if slices.Contains(cmd.Args, "--dump-single-json") {
			io.WriteString(cmd.Stdout, `{"id":"`+testID+`"}`)
		}
		return nil
	})
	if err := download(context.Background(), tool, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Info(context.Background(), testID); err != nil {
		t.Fatal(err)
	}
	if nice, err := exec.LookPath("nice"); err == nil && !strings.Contains(strings.Join(calls[0], " "), nice+" -n 19 "+tool.Bundled) {
		t.Errorf("a download not at the lowest priority: %q", calls[0])
	}
	if ionice, err := exec.LookPath("ionice"); err == nil && !strings.HasPrefix(strings.Join(calls[0], " "), ionice+" -c 3 ") {
		t.Errorf("a download not at idle disk priority: %q", calls[0])
	}
	// somebody waits for the answer
	if calls[1][0] != tool.Bundled {
		t.Errorf("info is niced: %q", calls[1])
	}
}

func TestDownloadFails(t *testing.T) {
	tool := script(t, `echo "wl-dl 1 2 NA 18"; echo "WARNING: please sign in" >&2
echo "ERROR: [site] `+testID+`: Video unavailable" >&2; exit 1`)
	err := download(context.Background(), tool, t.TempDir(), nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeUnavailable || e.Line != "ERROR: [site] "+testID+": Video unavailable" {
		t.Fatalf("%v", err)
	}

	// a tool that says nothing: why it ended
	err = download(context.Background(), script(t, "exit 3"), t.TempDir(), nil)
	if CodeOf(err) != CodeOther || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("%v", err)
	}

	// no tool at all
	tool = newTool(t, nil)
	tool.Bundled = filepath.Join(t.TempDir(), "none")
	if err = download(context.Background(), tool, t.TempDir(), nil); CodeOf(err) != CodeOther {
		t.Errorf("%v", err)
	}

	// the folder is not there
	if err = download(context.Background(), script(t, ""), filepath.Join(t.TempDir(), "gone"), nil); CodeOf(err) != CodeOther {
		t.Errorf("%v", err)
	}
}

// The reason is read from the end of a long error output.
func TestDownloadErrorAfterNoise(t *testing.T) {
	tool := newTool(t, func(cmd *exec.Cmd) error {
		noise := strings.Repeat("WARNING: something long enough to fill a buffer\n", 100)
		for range 100 {
			io.WriteString(cmd.Stderr, noise)
		}
		io.WriteString(cmd.Stderr, "ERROR: unable to write data: [Errno 28] No space left on device\n")
		return errors.New("exit status 1")
	})
	if err := download(context.Background(), tool, t.TempDir(), nil); CodeOf(err) != CodeNoSpace {
		t.Errorf("%v", err)
	}
}

func TestTailKeepsTheLast(t *testing.T) {
	w := &tail{n: 8}
	for _, s := range []string{"abc", "defgh", "ijklmnopqrstuvwxyz", "0", "12"} {
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if got := w.String(); got != "vwxyz012" {
		t.Errorf("%q", got)
	}
	if len(w.b) > 2*w.n {
		t.Errorf("holds %d bytes", len(w.b))
	}
}

// A loaded machine can take seconds to start a process. So the stall limit of
// the tests that must not stall is far above the pause between the steps of
// their scripts, and the scripts run longer than it.
const patient = 4 * time.Second

// stepping is a script that takes a step every quarter of a second, for longer
// than patient.
func stepping(step string) string {
	return "i=0\nwhile [ $i -lt 24 ]; do " + step + "; sleep 0.25; i=$((i+1)); done"
}

func TestStallKillsGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	// a launcher whose child hangs without writing anything
	tool := script(t, "sleep 60 &\necho $! > '"+pidFile+"'\nwait")
	tool.Stall = 3 * time.Second // time to start and say its pid
	start := time.Now()
	err := download(context.Background(), tool, t.TempDir(), nil)
	if CodeOf(err) != CodeStalled {
		t.Fatalf("%v", err)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Errorf("took %v", d)
	}
	wantGone(t, pidIn(t, pidFile))
}

func TestStallResetByGrowth(t *testing.T) {
	// merging writes into the folder and says nothing; into a folder of it too
	for name, file := range map[string]string{"in the folder": "video.temp.mp4", "below": "sub/video.part"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tool := script(t, "mkdir -p sub\n"+stepping("echo x >> "+file))
			tool.Stall = patient
			if err := download(context.Background(), tool, t.TempDir(), nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The merge's last pass rewrites the file where it is: its size stays, and the
// tool says nothing.
func TestStallResetByRewrite(t *testing.T) {
	for name, c := range map[string]struct {
		body    string
		stalled bool
	}{
		"rewritten":     {stepping("printf y | dd of=video.temp.mp4 bs=1 seek=$i conv=notrunc 2>/dev/null"), false},
		"left as it is": {"sleep 60", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			file := filepath.Join(dir, "video.temp.mp4")
			if err := os.WriteFile(file, []byte(strings.Repeat("x", 4096)), 0o644); err != nil {
				t.Fatal(err)
			}
			tool := script(t, c.body)
			tool.Stall = patient
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			err := download(ctx, tool, dir, nil)
			if c.stalled && CodeOf(err) != CodeStalled || !c.stalled && err != nil {
				t.Errorf("%v", err)
			}
			if st, err := os.Stat(file); err != nil || st.Size() != 4096 {
				t.Errorf("not rewritten in place: %v, %v", st, err)
			}
		})
	}
}

func TestStallAndProgressLines(t *testing.T) {
	// more bytes done: not stalled, though the folder keeps its size
	tool := script(t, stepping(`echo "wl-dl $i 100 NA 18"`))
	tool.Stall = patient
	if err := download(context.Background(), tool, t.TempDir(), nil); err != nil {
		t.Errorf("growing: %v", err)
	}
	// the same number over and over: stalled
	tool = script(t, `while :; do echo "wl-dl 7 100 NA 18"; sleep 0.1; done`)
	tool.Stall = time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := download(ctx, tool, t.TempDir(), nil); CodeOf(err) != CodeStalled {
		t.Errorf("stuck: %v", err)
	}
}

func TestCancelKillsGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	tool := script(t, "sleep 60 &\necho $! > '"+pidFile+"'\nwait")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- download(ctx, tool, t.TempDir(), nil) }()
	child := pidIn(t, pidFile)
	start := time.Now()
	cancel()
	err := <-done
	if !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	if d := time.Since(start); d >= killAfter {
		t.Errorf("a child that obeys SIGTERM took %v", d)
	}
	wantGone(t, child)
}

// A stop asks first (the tool removes its temp files), then forces.
func TestCancelAsksThenForces(t *testing.T) {
	dir := t.TempDir()
	pidFile, asked := filepath.Join(dir, "pid"), filepath.Join(dir, "asked")
	tool := script(t, "trap 'echo yes > \""+asked+"\"' TERM\n"+
		"sh -c 'trap \"\" TERM; exec sleep 60' &\necho $! > '"+pidFile+"'\nwhile :; do wait; sleep 0.1; done")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- download(ctx, tool, t.TempDir(), nil) }()
	child := pidIn(t, pidFile)
	time.Sleep(200 * time.Millisecond) // the child has set its trap
	start := time.Now()
	cancel()
	err := <-done
	if !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	if d := time.Since(start); d < 2500*time.Millisecond || d > 10*time.Second {
		t.Errorf("forced after %v, want about %v", d, killAfter)
	}
	if _, err := os.Stat(asked); err != nil {
		t.Errorf("not asked to stop first: %v", err)
	}
	wantGone(t, child)
}

// What the tool leaves behind in its group does not keep writing.
func TestLeftoverKilledAfterExit(t *testing.T) {
	for name, end := range map[string]string{"success": "exit 0", "failure": "exit 1"} {
		t.Run(name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			tool := script(t, "sleep 60 >/dev/null 2>&1 &\necho $! > '"+pidFile+"'\n"+end)
			err := download(context.Background(), tool, t.TempDir(), nil)
			if (err == nil) != (end == "exit 0") {
				t.Errorf("%v", err)
			}
			wantGone(t, pidIn(t, pidFile))
		})
	}
}

// A child that holds the output open after a successful end does not turn it
// into a failure.
func TestLeftoverHoldingOutput(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	tool := script(t, "sleep 60 &\necho $! > '"+pidFile+"'\nexit 0")
	if err := download(context.Background(), tool, t.TempDir(), nil); err != nil {
		t.Errorf("%v", err)
	}
	wantGone(t, pidIn(t, pidFile))
}

func TestLockInherited(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	lock, err := os.Create(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	tool := script(t, "echo $$ > '"+pidFile+"'\necho held >&3")
	var started []int
	err = tool.Download(context.Background(), DownloadRequest{ID: testID, Selector: "b", Dir: t.TempDir(),
		Lock: lock, Started: func(pgid int) { started = append(started, pgid) }}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(lock.Name()); string(b) != "held\n" {
		t.Errorf("fd 3 is not the lock: %q", b)
	}
	pid := pidIn(t, pidFile)
	if !slices.Equal(started, []int{pid}) || pid == syscall.Getpgrp() {
		t.Errorf("started %v, the tool leads group %d", started, pid)
	}
}

func TestStartedIsTheGroup(t *testing.T) {
	tool := script(t, "sleep 60 & wait")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := tool.Download(ctx, DownloadRequest{ID: testID, Selector: "b", Dir: t.TempDir(), Started: func(pgid int) {
		if got, err := syscall.Getpgid(pgid); err != nil || got != pgid {
			t.Errorf("Getpgid(%d) = %d, %v", pgid, got, err)
		}
		cancel()
	}}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}

// answer is a Tool whose info answer is out.
func answer(t *testing.T, out string) *Tool {
	return newTool(t, func(cmd *exec.Cmd) error {
		_, err := io.WriteString(cmd.Stdout, out)
		return err
	})
}

func TestInfo(t *testing.T) {
	tool := answer(t, `{"id":"`+testID+`","title":"T","age_limit":0,"formats":[{"format_id":"18"}]}`)
	info, err := tool.Info(context.Background(), testID)
	if err != nil || info.Title != "T" || len(info.Formats) != 1 {
		t.Fatalf("%+v, %v", info, err)
	}
	for _, bad := range []string{"", "not json", `{"id":"` + testID + `","title":"T"`, "null", "[]"} {
		if info, err := answer(t, bad).Info(context.Background(), testID); info != nil || CodeOf(err) != CodeOther {
			t.Errorf("answer %q: %v, %v", bad, info, err)
		}
	}
}

func TestInfoLive(t *testing.T) {
	for fields, live := range map[string]bool{
		`"live_status":"is_upcoming"`: true,
		`"live_status":"is_live"`:     true,
		`"live_status":"post_live"`:   true,
		`"is_live":true`:              true,
		`"live_status":"was_live"`:    false,
		`"live_status":"not_live"`:    false,
		`"live_status":null`:          false,
	} {
		info, err := answer(t, `{"id":"`+testID+`",`+fields+`}`).Info(context.Background(), testID)
		if live && (info != nil || CodeOf(err) != CodeLive) {
			t.Errorf("%s: %v, %v; want live", fields, info, err)
		}
		if !live && (info == nil || err != nil) {
			t.Errorf("%s: %v", fields, err)
		}
	}
}

func TestInfoAgeLimit(t *testing.T) {
	info, err := answer(t, `{"id":"`+testID+`","age_limit":18}`).Info(context.Background(), testID)
	if info != nil || CodeOf(err) != CodeSignIn {
		t.Errorf("18: %v, %v", info, err)
	}
	if _, err := answer(t, `{"id":"`+testID+`","age_limit":16}`).Info(context.Background(), testID); err != nil {
		t.Errorf("16: %v", err)
	}
}

func TestInfoOtherID(t *testing.T) {
	for _, out := range []string{`{"id":"aaaaaaaaaaa"}`, `{"title":"T"}`} {
		info, err := answer(t, out).Info(context.Background(), testID)
		if info != nil || CodeOf(err) != CodeOther {
			t.Errorf("%s: %v, %v", out, info, err)
		}
	}
}

func TestInfoTooLong(t *testing.T) {
	tool := newTool(t, func(cmd *exec.Cmd) error {
		io.WriteString(cmd.Stdout, `{"id":"`+testID+`"}`)
		blank := []byte(strings.Repeat(" ", 1<<20))
		for range maxInfo >> 20 {
			cmd.Stdout.Write(blank)
		}
		return nil
	})
	if info, err := tool.Info(context.Background(), testID); info != nil || CodeOf(err) != CodeOther {
		t.Errorf("%v, %v", info, err)
	}
}

func TestInfoFails(t *testing.T) {
	tool := script(t, `echo "ERROR: [site] `+testID+`: Private video. Sign in" >&2; exit 1`)
	if info, err := tool.Info(context.Background(), testID); info != nil || CodeOf(err) != CodeSignIn {
		t.Errorf("%v, %v", info, err)
	}
}

func TestInfoTimeoutAndCancel(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	tool := script(t, "sleep 60 &\necho $! > '"+pidFile+"'\nwait")
	tool.InfoTimeout = 3 * time.Second // time to start and say its pid
	if _, err := tool.Info(context.Background(), testID); CodeOf(err) != CodeStalled {
		t.Errorf("timeout: %v", err)
	}
	wantGone(t, pidIn(t, pidFile))

	os.Remove(pidFile)
	tool.InfoTimeout = 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := tool.Info(ctx, testID)
		done <- err
	}()
	child := pidIn(t, pidFile)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}
	wantGone(t, child)
}
