package queue

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// group starts a process in a group of its own, holding files, and returns what
// is closed when it has ended.
func group(t *testing.T, files ...*os.File) (pgid int, ended <-chan struct{}) {
	t.Helper()
	cmd := exec.Command("sh", "-c", "sleep 60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = files
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		cmd.Wait()
	}()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
	})
	return cmd.Process.Pid, done
}

func lockPath(t *testing.T) string { return filepath.Join(t.TempDir(), "download.lock") }

// held takes the lock of path, which is free.
func held(t *testing.T, path string) *os.File {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f, err := Lock(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestReapOrphan(t *testing.T) {
	path := lockPath(t)
	f := held(t, path)
	pgid, ended := group(t, f)
	put(t, path, strconv.Itoa(pgid)+"\n")
	f.Close() // only the process holds it now
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	if err := ReapOrphan(ctx, path, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < 200*time.Millisecond {
		t.Errorf("killed after %s, before the grace", waited)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the process lives")
	}
	held(t, path).Close()
}

// A free lock means nothing runs, whatever the file says.
func TestReapNothing(t *testing.T) {
	path := lockPath(t)
	pgid, ended := group(t)
	put(t, path, strconv.Itoa(pgid)+"\n")
	if err := ReapOrphan(context.Background(), path, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
		t.Error("the process was killed")
	case <-time.After(100 * time.Millisecond):
	}
	held(t, path).Close()
}

// The holder ends by itself within the grace: nothing is killed.
func TestReapWaitsForTheGrace(t *testing.T) {
	path := lockPath(t)
	f := held(t, path)
	pgid, ended := group(t)
	put(t, path, strconv.Itoa(pgid)+"\n")
	time.AfterFunc(100*time.Millisecond, func() { f.Close() })
	if err := ReapOrphan(context.Background(), path, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
		t.Error("the process was killed")
	case <-time.After(100 * time.Millisecond):
	}
}

// Without a group to kill, the holder is waited for.
func TestReapHolderWithoutGroup(t *testing.T) {
	path := lockPath(t)
	f := held(t, path)
	time.AfterFunc(150*time.Millisecond, func() { f.Close() })
	start := time.Now()
	if err := ReapOrphan(context.Background(), path, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < 150*time.Millisecond {
		t.Errorf("returned after %s, with the lock held", waited)
	}
}

func TestReapStops(t *testing.T) {
	path := lockPath(t)
	held(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if err := ReapOrphan(ctx, path, 10*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v", err)
	}
}

// What the file says is signalled only when it is a whole group id that is not
// everybody's or our own. Nothing is signalled here: a wrong answer would end
// the test run, and more.
func TestNamedGroup(t *testing.T) {
	own := strconv.Itoa(syscall.Getpgrp())
	for _, content := range []string{"", "\n", "12", "1\n", "0\n", "-5\n", "x\n", "12\n34\n", " 12\n", own + "\n"} {
		if pgid, ok := namedGroup(content); ok {
			t.Errorf("namedGroup(%q) = %d", content, pgid)
		}
	}
	if pgid, ok := namedGroup("999999\n"); !ok || pgid != 999999 {
		t.Errorf("namedGroup = %d, %v", pgid, ok)
	}
}

func TestSecondInstanceWaits(t *testing.T) {
	path := lockPath(t)
	first := held(t, path)
	got := make(chan *os.File, 1)
	go func() {
		f, err := Lock(context.Background(), path)
		if err != nil {
			t.Error(err)
		}
		got <- f
	}()
	select {
	case <-got:
		t.Fatal("two hold the lock")
	case <-time.After(200 * time.Millisecond):
	}
	first.Close()
	select {
	case f := <-got:
		f.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("the lock was not taken after its release")
	}
}

func TestLockStops(t *testing.T) {
	path := lockPath(t)
	held(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if f, err := Lock(ctx, path); !errors.Is(err, context.DeadlineExceeded) || f != nil {
		t.Errorf("Lock = %v, %v", f, err)
	}
}
