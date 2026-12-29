package downloader

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	// killAfter is the time a stopped command has to end by itself.
	killAfter = 3 * time.Second
	// waitDelay is how long the output may stay open after the stop, or after
	// the command's end: longer than killAfter, which closes it.
	waitDelay = killAfter + 2*time.Second
)

// inherited are the variables a command gets from the addon's environment,
// beside the LC_* ones. Everything else stays with the addon, the core's token
// and keys first of all: the updated tool is code fetched from the net.
var inherited = []string{
	"PATH", "HOME", "USER", "LOGNAME", "TZ", "ZONEINFO", "LANG", "LANGUAGE", "LD_LIBRARY_PATH", "SSL_CERT_FILE", "SSL_CERT_DIR",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy",
}

// command is tool with args in the environment of the tool's commands.
func (t *Tool) command(ctx context.Context, tool string, args ...string) *exec.Cmd {
	// a command that cannot make its temp files says so itself
	_ = os.MkdirAll(t.TmpDir, 0o700)
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = t.environ()
	return cmd
}

func (t *Tool) environ() []string {
	var env []string
	locale := false
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if value == "" || !slices.Contains(inherited, name) && !strings.HasPrefix(name, "LC_") {
			continue
		}
		locale = locale || name == "LANG" || name == "LC_ALL"
		env = append(env, kv)
	}
	if !locale {
		// without a locale file names outside ASCII fail
		env = append(env, "LANG=C.UTF-8")
	}
	return append(env,
		"TMPDIR="+t.TmpDir,
		"XDG_CACHE_HOME="+t.CacheDir,
		"DENO_DIR="+filepath.Join(t.CacheDir, "deno"),
		"DENO_NO_UPDATE_CHECK=1")
}

// run runs cmd in a process group of its own (the standalone tool is a
// launcher whose child does the work, and ffmpeg and Deno its children in
// turn) and tells started its id. The end of cmd's context asks the group to
// stop, and kills it killAfter later; nothing of the group is left when run
// returns.
func (t *Tool) run(cmd *exec.Cmd, started func(pgid int)) error {
	var kill *time.Timer
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		group := -cmd.Process.Pid
		kill = time.AfterFunc(killAfter, func() { syscall.Kill(group, syscall.SIGKILL) })
		err := syscall.Kill(group, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = waitDelay
	// until the command has ended
	defer dieWithAddon(cmd.SysProcAttr)()
	if t.Run != nil {
		return t.Run(cmd)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if started != nil {
		started(cmd.Process.Pid)
	}
	err := cmd.Wait()
	if kill != nil {
		kill.Stop()
	}
	// what outlived the command must not keep writing
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil // it ended well; a child of it held the output open
	}
	return err
}

// lowPriority runs cmd under nice -n 19 and ionice -c 3 where they exist.
func lowPriority(cmd *exec.Cmd) *exec.Cmd {
	args := cmd.Args
	if nice, err := exec.LookPath("nice"); err == nil {
		args = append([]string{nice, "-n", "19"}, args...)
	}
	if ionice, err := exec.LookPath("ionice"); err == nil {
		args = append([]string{ionice, "-c", "3"}, args...)
	}
	if len(args) != len(cmd.Args) {
		cmd.Path, cmd.Args = args[0], args
	}
	return cmd
}

// head keeps the first n bytes written to it and notes that there were more.
type head struct {
	n    int
	b    bytes.Buffer
	more bool
}

func (h *head) Write(p []byte) (int, error) {
	k := min(len(p), h.n-h.b.Len())
	h.b.Write(p[:k])
	h.more = h.more || k < len(p)
	return len(p), nil
}

// tail keeps the last n bytes written to it.
type tail struct {
	n int
	b []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	// cut now and then, not at every write
	if len(t.b) > 2*t.n {
		t.b = append(t.b[:0], t.b[len(t.b)-t.n:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.b[max(len(t.b)-t.n, 0):]) }
