package api

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
)

// The JSON shapes the web part and the apps read, and how they are made.

// videoView is a video of the web part.
type videoView struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Channel     string        `json:"channel"`
	DurationSec int           `json:"durationSec"`
	Poster      string        `json:"poster,omitempty"`
	Qualities   []qualityView `json:"qualities"` // empty unless it can be asked for
	Job         *jobView      `json:"job,omitempty"`
	// LibraryItemID is set when the library has the video.
	LibraryItemID int64 `json:"libraryItemId,omitempty"`
}

type qualityView struct {
	Ref       string `json:"ref"`
	Height    int    `json:"height"`
	Label     string `json:"label"`
	Detail    string `json:"detail"`
	SizeBytes int64  `json:"sizeBytes"`
	Transcode bool   `json:"transcode"`
	Default   bool   `json:"default"`
}

// jobView is a job of the web part, as one profile sees it.
type jobView struct {
	ID            string          `json:"id"`
	Title         string          `json:"title"`
	Channel       string          `json:"channel"`
	DurationSec   int             `json:"durationSec"`
	Poster        string          `json:"poster,omitempty"`
	Height        int             `json:"height"`
	State         queue.State     `json:"state"`
	Fraction      float64         `json:"fraction"`
	Text          string          `json:"text,omitempty"`
	Error         string          `json:"error,omitempty"`
	ErrorCode     downloader.Code `json:"errorCode,omitempty"`
	LibraryItemID int64           `json:"libraryItemId,omitempty"`
	Owner         string          `json:"owner,omitempty"` // for admins
	CanCancel     bool            `json:"canCancel"`
	CanRetry      bool            `json:"canRetry"`
	CanRemove     bool            `json:"canRemove"`
	CreatedAt     string          `json:"createdAt"`
}

// card is a video in an app's search.
type card struct {
	Ref           string    `json:"ref"`
	Way           string    `json:"way"`
	Label         string    `json:"label"`
	Title         string    `json:"title"`
	Detail        string    `json:"detail,omitempty"`
	Poster        string    `json:"poster,omitempty"`
	LibraryItemID int64     `json:"libraryItemId,omitempty"`
	State         *wayState `json:"state,omitempty"`
}

type step struct {
	Title string `json:"title"`
	Rows  []row  `json:"rows"`
	Note  string `json:"note,omitempty"`
	Empty string `json:"empty"`
}

type row struct {
	Ref     string   `json:"ref"`
	Label   string   `json:"label"`
	Detail  string   `json:"detail"`
	Badges  []string `json:"badges"`
	Current bool     `json:"current"`
	Final   bool     `json:"final"`
}

// wayState is how a download is doing, as an app draws it.
type wayState struct {
	Active        bool     `json:"active"`
	Fraction      *float64 `json:"fraction,omitempty"`
	Text          string   `json:"text,omitempty"`
	Cancel        bool     `json:"cancel,omitempty"`
	LibraryItemID int64    `json:"libraryItemId,omitempty"`
}

// untitled names a video nothing else is known about.
func (c caller) untitled(id string) string { return c.t("video.untitled", id) }

// imagePath is where the server has a cached picture ("": there is none).
func imagePath(name string) string {
	if name == "" {
		return ""
	}
	return "/api/images/" + name
}

// picture is the video's picture: its job's, else the one cached now.
func (s *server) picture(ctx context.Context, k known) string {
	if k.job != nil && k.job.Image != "" {
		return k.job.Image
	}
	return s.poster(ctx, k.id)
}

// describe names a video: as the site tells of it, else as its job does. A
// video in the library has the library's title.
func (s *server) describe(ctx context.Context, c caller, k known) (title, channel string, seconds int) {
	if j := k.job; j != nil {
		title, channel, seconds = j.Title, j.Channel, j.DurationSec
	}
	switch {
	case k.info != nil:
		title, channel, seconds = k.info.Title, k.info.ChannelName(), int(k.info.Duration)
	case k.item > 0:
		item, err := s.d.Core.Item(ctx, k.item)
		if err != nil {
			log.Printf("weblink: %s: library item %d: %v", k.id, k.item, err)
		} else if item.Title != "" {
			title = item.Title
		}
	}
	if title == "" {
		title = c.untitled(k.id)
	}
	return title, channel, seconds
}

func (s *server) videoView(ctx context.Context, c caller, k known) videoView {
	v := videoView{ID: k.id, Qualities: []qualityView{}, LibraryItemID: k.item}
	v.Title, v.Channel, v.DurationSec = s.describe(ctx, c, k)
	v.Poster = imagePath(s.picture(ctx, k))
	if k.info != nil {
		v.Qualities = qualityViews(c, k.id, video.Qualities(k.info))
	}
	if k.job != nil {
		job := s.jobView(c, *k.job)
		v.Job = &job
	}
	return v
}

// qualityViews are the rows of qs for the video, never nil.
func qualityViews(c caller, id string, qs []video.Quality) []qualityView {
	views := make([]qualityView, 0, len(qs))
	for _, q := range qs {
		var detail []string
		if size := sizeText(c.lang, q.Size); size != "" {
			detail = append(detail, size)
		}
		if q.Transcode {
			detail = append(detail, c.t("quality.transcode"))
		}
		height := strconv.Itoa(q.Height)
		views = append(views, qualityView{
			Ref: "q:" + id + ":" + height, Height: q.Height, Label: height + "p", Detail: strings.Join(detail, " · "),
			SizeBytes: q.Size, Transcode: q.Transcode, Default: q.Default,
		})
	}
	return views
}

// fraction is how much of the job is shown as done: the download's share, and
// all of it once the file is being made.
func fraction(j queue.Job) float64 {
	switch j.State {
	case queue.StateProcessing, queue.StateImporting, queue.StateDone:
		return 1
	}
	return j.Fraction
}

// stateText says where the job is, or why it failed.
func (c caller) stateText(j queue.Job) string {
	switch j.State {
	case queue.StateDownloading:
		// a hair more: 0.29 is 28.999… hundredths
		return c.t("state.downloading", int(j.Fraction*100+1e-9))
	case queue.StateError:
		return errorText(c.lang, j.ErrorCode, j.ErrorReason)
	}
	return c.t("state." + string(j.State))
}

func (s *server) jobView(c caller, j queue.Job) jobView {
	image := j.Image
	if image == "" {
		image = s.remembered(j.VideoID)
	}
	v := jobView{
		ID: j.VideoID, Title: j.Title, Channel: j.Channel, DurationSec: j.DurationSec, Poster: imagePath(image),
		Height: j.Height, State: j.State, Fraction: fraction(j), LibraryItemID: j.LibraryItemID,
		CanCancel: c.canCancel(j),
		CanRetry:  c.may(j) && j.State == queue.StateError,
		CanRemove: c.may(j) && !active(j.State),
		CreatedAt: j.CreatedAt.Format(time.RFC3339),
	}
	if j.State == queue.StateError {
		v.Error, v.ErrorCode = c.stateText(j), j.ErrorCode
	} else {
		v.Text = c.stateText(j)
	}
	if c.user.IsAdmin {
		v.Owner = j.OwnerName
	}
	return v
}

// wayState is the state of a video with this job (nil: none) and library item
// (0: not known to be there).
func (c caller) wayState(j *queue.Job, item int64) wayState {
	if item == 0 && j != nil && j.State == queue.StateDone {
		item = j.LibraryItemID
	}
	whole := 1.0
	switch {
	case item > 0:
		return wayState{Fraction: &whole, Text: c.t("state.done"), LibraryItemID: item}
	case j == nil:
		return wayState{}
	}
	st := wayState{Active: active(j.State), Text: c.stateText(*j), Cancel: c.canCancel(*j)}
	if st.Active && j.State != queue.StateQueued {
		f := fraction(*j)
		st.Fraction = &f
	}
	return st
}

// byline is «channel · m:ss», with what of the two is known.
func byline(channel string, seconds int) string {
	var parts []string
	if channel != "" {
		parts = append(parts, channel)
	}
	if seconds > 0 {
		parts = append(parts, fmt.Sprintf("%d:%02d", seconds/60, seconds%60))
	}
	return strings.Join(parts, " · ")
}

// card is the video's card. A video that cannot be asked about, and has no job,
// still gets one: it says why.
func (s *server) card(ctx context.Context, c caller, k known) card {
	out := card{Ref: "v:" + k.id, Way: way, Label: c.t("card.download")}
	if k.err != nil && k.job == nil {
		out.Title, out.Detail = c.untitled(k.id), c.t(lookupRefusal(k.id, k.err).key)
		return out
	}
	title, channel, seconds := s.describe(ctx, c, k)
	out.Title, out.Poster = title, imagePath(s.picture(ctx, k))
	if k.item > 0 {
		out.Detail, out.LibraryItemID = c.t("card.inLibrary"), k.item
	} else {
		out.Detail = byline(channel, seconds)
	}
	if k.job != nil {
		st := c.wayState(k.job, k.item)
		out.State = &st
	}
	return out
}
