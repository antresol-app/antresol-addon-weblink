// Package queue takes the videos asked for into the library, one at a time: the
// jobs, kept on disk across restarts, the worker that does them and the lock
// that lets only one download run.
package queue

import (
	"context"
	"errors"
	"os/exec"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

// State is how far a job is.
type State string

const (
	StateQueued      State = "queued"
	StateDownloading State = "downloading"
	StateProcessing  State = "processing" // the video's folder is put together
	StateImporting   State = "importing"  // it goes into the library
	StateDone        State = "done"
	StateError       State = "error"
)

// active reports a job that has yet to end.
func (s State) active() bool {
	switch s {
	case StateQueued, StateDownloading, StateProcessing, StateImporting:
		return true
	}
	return false
}

func (s State) known() bool { return s.active() || s == StateDone || s == StateError }

// Job is one video somebody asked for.
type Job struct {
	VideoID     string `json:"videoId"`
	Title       string `json:"title"`
	Channel     string `json:"channel"`
	DurationSec int    `json:"durationSec"`
	Image       string `json:"image"`
	Height      int    `json:"height"`    // the quality asked for
	Transcode   bool   `json:"transcode"` // the server may convert it while playing
	Size        int64  `json:"size"`      // estimated bytes
	// Done and Fraction tell how far the download is.
	Done     int64   `json:"done"`
	Fraction float64 `json:"fraction"`

	OwnerID   int64  `json:"ownerId"`
	OwnerUID  string `json:"ownerUid"`
	OwnerName string `json:"ownerName"`
	Lang      string `json:"lang"`

	State       State             `json:"state"`
	ErrorCode   downloader.Code   `json:"errorCode,omitempty"`
	ErrorReason downloader.Reason `json:"errorReason,omitempty"`
	// Root is the movies folder the job works in, Folder the name of the
	// video's folder in the library.
	Root   string `json:"root,omitempty"`
	Folder string `json:"folder,omitempty"`
	// Selector is the format selector of what the work folder holds; Fetched:
	// its download ended, the video there is whole.
	Selector      string `json:"selector,omitempty"`
	Fetched       bool   `json:"fetched,omitempty"`
	LibraryItemID int64  `json:"libraryItemId,omitempty"`

	CreatedAt time.Time `json:"createdAt"` // when it was queued, last of all
	UpdatedAt time.Time `json:"updatedAt"`
}

// Actor is who wants to change a job.
type Actor struct {
	UID     string
	IsAdmin bool
}

// may reports whether a may cancel or retry the job: its owner and admins.
func (a Actor) may(j *Job) bool {
	return a.IsAdmin || a.UID != "" && a.UID == j.OwnerUID
}

// Core is what the queue asks of the server; *addonkit.Client is one.
type Core interface {
	Info(context.Context) (addonkit.Info, error)
	RefFiles(context.Context, string) ([]addonkit.RefFile, error)
	Import(context.Context, []string, string, int64) (addonkit.ImportResult, error)
	Event(context.Context, string, any) error
}

// Tool downloads, and runs ffmpeg; *downloader.Tool is one.
type Tool interface {
	Download(context.Context, downloader.DownloadRequest, func(downloader.Progress)) error
	// FFmpegCommand runs ffmpeg the tool's way; nil: there is none.
	FFmpegCommand() func(context.Context, ...string) *exec.Cmd
}

// Videos tells about videos; *downloader.InfoCache is one.
type Videos interface {
	Get(context.Context, string) (*video.Info, error)
	Forget(string)
}

// Deps are what a queue works with.
type Deps struct {
	Core   Core
	Tool   Tool
	Videos Videos
	// Free is the free space of the disk of a folder (nil: library.FreeBytes).
	Free func(string) (int64, error)
	// Backoff are the waits between the tries of an import (nil: 5 s, 15 s,
	// 60 s, 5 min).
	Backoff []time.Duration
	// Now is the time (nil: time.Now).
	Now func() time.Time
	// Sweep is how long an idle worker waits before it looks for the old work
	// of failed jobs again (0: 1 h).
	Sweep time.Duration
	// TmpDir is the download tool's temp folder: what stopped runs left there is
	// removed while no download runs ("": nothing is).
	TmpDir string
	// Locale is the server's language, which a video's genre is written in.
	Locale string
}

// Ref is the library reference of the video with this id.
func Ref(videoID string) string { return "link:" + videoID }

var (
	ErrNotFound  = errors.New("no such job")
	ErrForbidden = errors.New("not your job")
	ErrBusy      = errors.New("the job cannot be changed now")
	ErrEnded     = errors.New("the job has ended")
)
