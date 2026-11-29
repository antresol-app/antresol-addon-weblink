// Package downloader runs the download tool: what it is asked, the process it
// runs in, what it says while downloading and why it failed.
package downloader

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/link"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
)

const (
	// stallAfter: a download that brings nothing for this long is stopped.
	stallAfter = 5 * time.Minute
	// infoTimeout bounds a question about a video.
	infoTimeout = 45 * time.Second
	// maxInfo is the longest answer about a video that is read.
	maxInfo = 32 << 20
	// maxErrors is how much of the end of the error output is kept.
	maxErrors = 64 << 10
	// ageRestricted is the age_limit of a video that wants a signed-in adult.
	ageRestricted = 18
)

var errBadID = &Error{Code: CodeOther, Line: "not a video id"}

// Tool is the download tool: Bundled is the binary the release ships, and the
// copy in ToolsDir (updated daily) is used while it works. Its paths are
// absolute: a download runs in a folder of its own.
type Tool struct {
	Bundled, ToolsDir, Deno, CacheDir, TmpDir string
	// FFmpeg is the core's ffmpeg ("" = "ffmpeg"; nil as well).
	FFmpeg func() string
	// Run runs a command (nil: cmd.Run; tests).
	Run func(*exec.Cmd) error
	// Stall and InfoTimeout override the limits (0: 5 min, 45 s).
	Stall, InfoTimeout time.Duration

	cur atomic.Value // string: the binary used now
	upd sync.Mutex
}

// Current is the binary commands use now: the updated copy once it has
// answered --version, else the bundled one.
func (t *Tool) Current() string {
	if v, _ := t.cur.Load().(string); v != "" {
		return v
	}
	return t.Bundled
}

// FFmpegPath is the ffmpeg the tool merges with ("" when there is none).
func (t *Tool) FFmpegPath() string {
	name := ""
	if t.FFmpeg != nil {
		name = t.FFmpeg()
	}
	if name == "" {
		name = "ffmpeg"
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return path
}

// FFmpegCommand is how ffmpeg is run for what the addon itself makes of a
// download: at the lowest priority and in the environment of the tool's
// commands, without the addon's secrets. nil: there is no ffmpeg.
func (t *Tool) FFmpegCommand() func(ctx context.Context, args ...string) *exec.Cmd {
	path := t.FFmpegPath()
	if path == "" {
		return nil
	}
	return func(ctx context.Context, args ...string) *exec.Cmd {
		return lowPriority(t.command(ctx, path, args...))
	}
}

// Info asks about a video. A running or coming live stream and a video that
// wants a signed-in viewer are errors. The error is ctx's own when ctx ended,
// else an *Error.
func (t *Tool) Info(ctx context.Context, id string) (*video.Info, error) {
	if !link.ValidID(id) {
		return nil, errBadID
	}
	limit := t.InfoTimeout
	if limit <= 0 {
		limit = infoTimeout
	}
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	stdout := &head{n: maxInfo}
	stderr := &tail{n: maxErrors}
	// somebody waits for the answer: not at a low priority
	cmd := t.command(limited, t.Current(), t.InfoArgs(id)...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := t.run(cmd, nil); err != nil {
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case limited.Err() != nil:
			return nil, &Error{Code: CodeStalled, Line: fmt.Sprintf("no answer in %s", limit)}
		}
		return nil, failure(stderr.String(), err)
	}
	if stdout.more {
		return nil, &Error{Code: CodeOther, Line: "the answer is too long"}
	}
	var info video.Info
	if err := json.Unmarshal(stdout.b.Bytes(), &info); err != nil {
		return nil, &Error{Code: CodeOther, Line: "unreadable answer: " + err.Error()}
	}
	switch {
	case info.ID != id:
		return nil, &Error{Code: CodeOther, Line: "the answer is about another video"}
	case info.IsLive || info.LiveStatus == "is_live" || info.LiveStatus == "is_upcoming" || info.LiveStatus == "post_live":
		return nil, &Error{Code: CodeLive, Line: "the video is live or not out yet"}
	case info.AgeLimit >= ageRestricted:
		return nil, &Error{Code: CodeSignIn, Line: "the video is age-restricted"}
	}
	return &info, nil
}

// DownloadRequest is one download.
type DownloadRequest struct {
	ID, Selector, Dir string
	Lock              *os.File       // inherited by the process (as fd 3); may be nil
	Started           func(pgid int) // the process group of the running tool; may be nil
}

// Download downloads a video into r.Dir, at the lowest priority, going on from
// the partial files there; on (may be nil) hears its progress. When it returns
// nothing of the tool is running. The error is ctx's own when ctx ended, else
// an *Error.
func (t *Tool) Download(ctx context.Context, r DownloadRequest, on func(Progress)) error {
	if !link.ValidID(r.ID) {
		return errBadID
	}
	if r.Dir == "" {
		return &Error{Code: CodeOther, Line: "no folder to download into"}
	}
	limit := t.Stall
	if limit <= 0 {
		limit = stallAfter
	}
	running, cancel := context.WithCancel(ctx)
	defer cancel()

	var moved atomic.Int64 // counts the changes of the bytes done
	done := int64(-1)
	stdout := &lines{line: func(s string) {
		p, ok := parseProgress(s)
		if !ok {
			return
		}
		if p.Done != done {
			done = p.Done
			moved.Add(1)
		}
		if on != nil {
			on(p)
		}
	}}
	stderr := &tail{n: maxErrors}
	cmd := lowPriority(t.command(running, t.Current(), t.DownloadArgs(r.ID, r.Selector)...))
	cmd.Dir = r.Dir
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if r.Lock != nil {
		cmd.ExtraFiles = []*os.File{r.Lock}
	}
	stalled := watchStall(running, r.Dir, limit, &moved, cancel)
	err := t.run(cmd, r.Started)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case stalled.Load():
		return &Error{Code: CodeStalled, Line: fmt.Sprintf("no progress for %s", limit)}
	}
	return failure(stderr.String(), err)
}

// failure is why a command failed: what its error output says, or, when that
// is empty, how it ended.
func failure(output string, err error) error {
	e := Classify(output)
	if e.Line == "" {
		e.Line = err.Error()
	}
	return e
}
