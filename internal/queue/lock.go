package queue

import (
	"context"
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The download lock is a flock held by the instance that works in a work folder
// and by its running download, which inherits it. While a download runs the
// file names its process group.

const lockPoll = 50 * time.Millisecond

// Lock takes the lock of the file at path, made when missing, waiting until it
// is free or ctx ends. Closing the file releases it, unless a process it was
// passed to still holds it: it is never unlocked.
func Lock(ctx context.Context, path string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// closed on exec: only the command it is passed to gets it
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, &os.PathError{Op: "flock", Path: path, Err: err}
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

// ReapOrphan waits until the lock of path is free. A download that still holds
// it after grace is killed: that of an instance that is gone, or that should be.
func ReapOrphan(ctx context.Context, path string, grace time.Duration) error {
	for {
		// a context that has ended already would not even try the lock
		limited, cancel := context.WithTimeout(ctx, max(grace, lockPoll))
		f, err := Lock(limited, path)
		cancel()
		switch {
		case err == nil:
			return f.Close()
		case ctx.Err() != nil:
			return ctx.Err()
		case !errors.Is(err, context.DeadlineExceeded):
			return err
		}
		// the killed processes may take a moment: the next round waits for them
		killHolder(path)
	}
}

// killHolder kills the process group the held lock file names. That the lock is
// held proves the group is there: the file is emptied before a download and
// after it.
func killHolder(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		log.Printf("weblink: download lock: %v", err)
		return
	}
	pgid, ok := namedGroup(string(b))
	if !ok {
		return
	}
	log.Printf("weblink: stopping the download left running (process group %d)", pgid)
	if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		log.Printf("weblink: stop of the download: %v", err)
	}
}

// namedGroup is the process group the content of a lock file names. A line cut
// short names none, and none names our own group or, as 1 would, every process.
func namedGroup(content string) (pgid int, ok bool) {
	line, whole := strings.CutSuffix(content, "\n")
	pgid, err := strconv.Atoi(line)
	if !whole || err != nil || pgid <= 1 || pgid == syscall.Getpgrp() {
		return 0, false
	}
	return pgid, true
}

// writeGroup names in the held lock file f the process group of the download.
func writeGroup(f *os.File, pgid int) {
	clearGroup(f)
	if _, err := f.WriteAt([]byte(strconv.Itoa(pgid)+"\n"), 0); err != nil {
		log.Printf("weblink: download lock: %v", err)
	}
}

// clearGroup empties the held lock file f: no download runs.
func clearGroup(f *os.File) {
	if err := f.Truncate(0); err != nil {
		log.Printf("weblink: download lock: %v", err)
	}
}
