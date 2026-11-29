package downloader

import (
	"bytes"
	"context"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// progressMark starts a progress line (progressTemplate).
	progressMark = "wl-dl"
	// maxLine is the longest line of output that is read.
	maxLine = 4 << 10
)

// Progress is how far the download of one format is. A video and its sound
// are downloaded one after the other.
type Progress struct {
	Format      string
	Done, Total int64 // bytes; Total 0 = unknown
}

// parseProgress reads «wl-dl <done> <total> <estimated total> <format>», where
// a number the tool does not know is NA.
func parseProgress(line string) (Progress, bool) {
	f := strings.Fields(line)
	if len(f) != 5 || f[0] != progressMark {
		return Progress{}, false
	}
	done, ok := byteCount(f[1])
	if !ok {
		return Progress{}, false
	}
	total, ok := byteCount(f[2])
	if !ok {
		total, _ = byteCount(f[3])
	}
	return Progress{Format: f[4], Done: done, Total: total}, true
}

// byteCount reads a count, a fraction too (an estimate); 0, false for NA and
// whatever is no count of bytes.
func byteCount(s string) (int64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !(v >= 0 && v < 1<<62) {
		return 0, false
	}
	return int64(v), true
}

// lines calls line for each whole line written to it; a line over maxLine is
// dropped.
type lines struct {
	line func(string)
	buf  []byte
	long bool // the line being written is dropped
}

func (l *lines) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		part, rest, whole := bytes.Cut(p, []byte("\n"))
		p = rest
		l.long = l.long || len(l.buf)+len(part) > maxLine
		if !l.long {
			l.buf = append(l.buf, part...)
		}
		if whole {
			if !l.long {
				l.line(string(l.buf))
			}
			l.buf, l.long = l.buf[:0], false
		}
	}
	return n, nil
}

// watchStall calls stop, and sets the flag it returns, once for limit moved has
// not changed, nor the size of what dir holds, and nothing there was written:
// merging says nothing, and its last pass rewrites the file where it is. It
// ends with ctx.
func watchStall(ctx context.Context, dir string, limit time.Duration, moved *atomic.Int64, stop func()) *atomic.Bool {
	var stalled atomic.Bool
	go func() {
		tick := time.NewTicker(max(min(limit/4, 2*time.Second), time.Millisecond))
		defer tick.Stop()
		size, written := treeState(dir)
		count, since := moved.Load(), time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			s, w := treeState(dir)
			if c := moved.Load(); s != size || w.After(written) || c != count {
				size, written, count, since = s, w, c, time.Now()
			} else if time.Since(since) >= limit {
				stalled.Store(true)
				stop()
				return
			}
		}
	}()
	return &stalled
}

// treeState is the bytes of the files in dir and below, and when the one
// written last was.
func treeState(dir string) (size int64, written time.Time) {
	// a file that goes away while it is looked at counts as gone
	filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		if info, err := e.Info(); err == nil {
			size += info.Size()
			if info.ModTime().After(written) {
				written = info.ModTime()
			}
		}
		return nil
	})
	return size, written
}
