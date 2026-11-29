package downloader

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fakeTool answers like the download tool: --version prints versions[tool], -U sets
// that tool's version to updated.
type fakeTool struct {
	mu       sync.Mutex
	versions map[string]string
	updated  string
	calls    [][]string
}

func (f *fakeTool) run(cmd *exec.Cmd) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	args := cmd.Args
	f.calls = append(f.calls, args)
	tool := ""
	for _, a := range args { // nice and ionice wrap it: find it
		if _, ok := f.versions[a]; ok {
			tool = a
		}
	}
	switch {
	case slices.Contains(args, "--version"):
		v := f.versions[tool]
		if v == "" {
			return errors.New("exec format error")
		}
		cmd.Stdout.Write([]byte(v + "\n"))
	case slices.Contains(args, "-U"):
		f.versions[tool] = f.updated
	default:
		return errors.New("unexpected command")
	}
	return nil
}

func updateTool(t *testing.T, updated string) (*Tool, *fakeTool) {
	f := &fakeTool{versions: map[string]string{}, updated: updated}
	tool := newTool(t, f.run)
	f.versions[tool.Bundled] = "2026.10.26"
	f.versions[tool.copyPath()] = ""
	return tool, f
}

func TestUpdateUsesTheCopyAndFallsBack(t *testing.T) {
	tool, f := updateTool(t, "2026.11.30")
	if tool.Current() != tool.Bundled {
		t.Fatal("before an update")
	}
	tool.Update(context.Background())
	if tool.Current() != tool.copyPath() || f.versions[tool.copyPath()] != "2026.11.30" {
		t.Fatalf("after an update: %s %v", tool.Current(), f.versions)
	}
	// a broken update: the bundled one again, the copy removed
	f.updated = ""
	tool.Update(context.Background())
	if tool.Current() != tool.Bundled {
		t.Fatalf("broken update: %s", tool.Current())
	}
	if _, err := os.Stat(tool.copyPath()); err == nil {
		t.Fatal("kept a broken copy")
	}
	// a newer bundled tool (a new release) replaces an older copy
	f.updated = "2026.10.01"
	tool.Update(context.Background()) // copy at 2026.10.01 after -U
	f.versions[tool.Bundled] = "2026.12.01"
	f.updated = "2026.12.01"
	tool.Update(context.Background())
	if tool.Current() != tool.copyPath() || f.versions[tool.copyPath()] != "2026.12.01" {
		t.Fatalf("newer bundled: %v", f.versions)
	}
}

func TestUpdateCommands(t *testing.T) {
	tool, f := updateTool(t, "2026.11.30")
	tool.Update(context.Background())
	var update string
	for _, c := range f.calls {
		line := strings.Join(c, " ")
		// no config file of the machine adds options to the tool
		if !strings.Contains(line, " --ignore-config --no-plugin-dirs ") {
			t.Errorf("reads settings: %s", line)
		}
		if slices.Contains(c, "-U") {
			update = line
		}
	}
	if !strings.Contains(update, tool.copyPath()) {
		t.Fatalf("updated: %q", update)
	}
	if nice, err := exec.LookPath("nice"); err == nil && !strings.Contains(update, nice+" -n 19 "+tool.copyPath()) {
		t.Errorf("not at the lowest priority: %s", update)
	}
}

// A stop of the addon in the middle of an update says nothing about the copy.
func TestUpdateStopped(t *testing.T) {
	tool, f := updateTool(t, "2026.11.30")
	tool.Update(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	tool.Run = func(cmd *exec.Cmd) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if slices.Contains(cmd.Args, "-U") {
			cancel()
			return context.Canceled
		}
		return f.run(cmd)
	}
	tool.Update(ctx)
	if _, err := os.Stat(tool.copyPath()); err != nil || tool.Current() != tool.copyPath() {
		t.Errorf("current %s, copy %v", tool.Current(), err)
	}
}

func TestLoop(t *testing.T) {
	tool, f := updateTool(t, "2026.11.30")
	synctest.Test(t, func(t *testing.T) {
		updates := func() (n int) {
			synctest.Wait()
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, c := range f.calls {
				if slices.Contains(c, "-U") {
					n++
				}
			}
			return n
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			tool.Loop(ctx)
		}()
		for _, c := range []struct {
			after time.Duration
			want  int
		}{{0, 1}, {23 * time.Hour, 1}, {time.Hour, 2}, {24 * time.Hour, 3}} {
			time.Sleep(c.after)
			if got := updates(); got != c.want {
				t.Errorf("after %v more: %d updates, want %d", c.after, got, c.want)
			}
		}
		cancel()
		<-done
	})
}
