// Package api is what the web part and the apps ask of the addon: the web
// routes (/api/…) and the app protocol (/api/app…), two shapes over the same
// library, queue and lookups. Every route is for adults without an age limit
// and for admins only.
package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/link"
	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

const (
	// maxBody bounds a request's body.
	maxBody = 64 << 10
	// answerWithin is how long a request may take: the core's proxy gives it up
	// after 60 s, and its answer then says nothing of why.
	answerWithin = 50 * time.Second
	// posterWait bounds the caching of a video's picture, as does half of the
	// time the request has left: after it the video goes without one.
	posterWait = 10 * time.Second
	// maxPosters is how many picture names are remembered at most.
	maxPosters = 1000
)

// heights are the qualities a ref may name, as it writes them.
var heights = map[string]int{
	"144": 144, "240": 240, "360": 360, "480": 480, "720": 720, "1080": 1080, "1440": 1440, "2160": 2160,
}

// Deps are what the API works with.
type Deps struct {
	Queue  *queue.Queue
	Videos queue.Videos
	Core   interface {
		Item(context.Context, int64) (addonkit.Item, error)
		CacheImage(context.Context, string) (string, error)
	}
	// Locale is the server's language, for a profile that names none.
	Locale string
}

type server struct {
	d      Deps
	within time.Duration // how long a request has to be answered in

	mu      sync.Mutex
	posters map[string]string // video id: its picture in the server's image cache

	unknown sync.Once // a request without a profile is logged once
}

// handler answers a request of a profile that may use the addon.
type handler func(http.ResponseWriter, *http.Request, caller)

// New serves the /api/ routes.
func New(d Deps) http.Handler { return newHandler(d, answerWithin) }

// newHandler is New with the time a request has to be answered in.
func newHandler(d Deps, within time.Duration) http.Handler {
	s := &server{d: d, within: within, posters: map[string]string{}}
	mux := http.NewServeMux()
	route := func(pattern string, h handler) { mux.Handle(pattern, s.gate(h)) }
	s.web(route)
	s.app(route)
	route("/api/", func(w http.ResponseWriter, r *http.Request, c caller) { c.refuse(w, r, notFound) })
	return mux
}

// gate lets through to h only a profile that may use the addon.
func (s *server) gate(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := addonkit.UserFrom(r)
		// a header that names nobody is no profile
		if !ok || u.ID == 0 && u.UID == "" {
			// every request may be like this one, and what it carries is not
			// for the log
			s.unknown.Do(func() {
				log.Print("weblink: refused a request: its user header is missing, broken, stale or wrongly signed " +
					"(logged once)")
			})
			caller{lang: s.lang("")}.refuse(w, r, &refusal{status: http.StatusForbidden, key: "forbidden"})
			return
		}
		c := caller{user: *u, lang: s.lang(u.Lang)}
		switch {
		case u.IsKid:
			c.refuse(w, r, &refusal{http.StatusForbidden, "forbidden.kid", "forbidden.kid"})
		case !u.IsAdmin && u.MaxRating != "":
			c.refuse(w, r, &refusal{http.StatusForbidden, "forbidden.limit", "forbidden.limit"})
		default:
			// whatever is asked on the way to the answer ends in time for it
			ctx, cancel := context.WithTimeout(r.Context(), s.within)
			defer cancel()
			h(w, r.WithContext(ctx), c)
		}
	})
}

// lang is the language of the texts for a profile that asks for this one.
func (s *server) lang(asked string) string {
	if asked == "" {
		asked = s.d.Locale
	}
	if asked == "en" {
		return "en"
	}
	return "ru"
}

// caller is the profile that asks, and the language it reads.
type caller struct {
	user addonkit.User
	lang string
}

func (c caller) t(key string, args ...any) string { return text(c.lang, key, args...) }

func (c caller) actor() queue.Actor { return queue.Actor{UID: c.user.UID, IsAdmin: c.user.IsAdmin} }

// may reports whether the job is the caller's to see in the list and to change:
// its owner's, and every job an admin's.
func (c caller) may(j queue.Job) bool {
	return c.user.IsAdmin || c.user.UID != "" && c.user.UID == j.OwnerUID
}

// canCancel reports whether the caller may stop the job now.
func (c caller) canCancel(j queue.Job) bool {
	return c.may(j) && active(j.State) && j.State != queue.StateImporting
}

// active reports a job that has yet to end.
func active(s queue.State) bool {
	switch s {
	case queue.StateQueued, queue.StateDownloading, queue.StateProcessing, queue.StateImporting:
		return true
	}
	return false
}

// refusal is an answer that is not 200: its status, the key of its text and, on
// a web route, its code ("": none).
type refusal struct {
	status    int
	key, code string
}

var (
	badRequest = &refusal{status: http.StatusBadRequest, key: "bad"}
	notFound   = &refusal{status: http.StatusNotFound, key: "notfound"}
)

func (c caller) refuse(w http.ResponseWriter, r *http.Request, no *refusal) {
	body := map[string]string{"error": c.t(no.key)}
	// the app protocol's errors are their text alone
	if no.code != "" && r.URL.Path != "/api/app" && !strings.HasPrefix(r.URL.Path, "/api/app/") {
		body["code"] = no.code
	}
	addonkit.WriteJSON(w, no.status, body)
}

// lookupRefusal is the answer about a video that cannot be asked about.
func lookupRefusal(id string, err error) *refusal {
	log.Printf("weblink: %s: %v", id, err)
	code := downloader.CodeOf(err)
	if errors.Is(err, context.DeadlineExceeded) {
		code = downloader.CodeStalled
	}
	key := errorKey(code)
	// a question that ran out of time, the request's or the tool's own: the
	// text of a stalled download would not fit
	if code == downloader.CodeStalled {
		key = "slow"
	}
	status := http.StatusBadGateway
	switch code {
	case downloader.CodeUnavailable, downloader.CodeSignIn, downloader.CodeLive:
		status = http.StatusUnprocessableEntity
	case downloader.CodeBotCheck:
		status = http.StatusServiceUnavailable
	}
	return &refusal{status, key, string(code)}
}

// coreRefusal is the answer when the server does not say whether the library
// has a video.
func coreRefusal(id string, err error) *refusal {
	log.Printf("weblink: %s: library: %v", id, err)
	key := "error.other"
	if errors.Is(err, context.DeadlineExceeded) {
		key = "slow"
	}
	return &refusal{status: http.StatusBadGateway, key: key}
}

// queueRefusal is the answer when the queue does not do what was asked.
func queueRefusal(err error) *refusal {
	switch {
	case errors.Is(err, queue.ErrForbidden):
		return &refusal{status: http.StatusForbidden, key: "forbidden.owner"}
	case errors.Is(err, queue.ErrNotFound):
		return notFound
	case errors.Is(err, queue.ErrBusy):
		return &refusal{status: http.StatusConflict, key: "busy"}
	}
	log.Printf("weblink: %v", err)
	return &refusal{status: http.StatusInternalServerError, key: "error.other"}
}

// parseQuality reads the ref of a quality, q:<id>:<height>.
func parseQuality(ref string) (id string, height int, ok bool) {
	rest, ok := strings.CutPrefix(ref, "q:")
	if !ok {
		return "", 0, false
	}
	id, written, _ := strings.Cut(rest, ":")
	height, ok = heights[written]
	if !ok || !link.ValidID(id) {
		return "", 0, false
	}
	return id, height, true
}

// parseVideo reads the ref of a video, v:<id>.
func parseVideo(ref string) (id string, ok bool) {
	id, ok = strings.CutPrefix(ref, "v:")
	if !ok || !link.ValidID(id) {
		return "", false
	}
	return id, true
}

// parseRef reads either ref: the video it is about.
func parseRef(ref string) (id string, ok bool) {
	if id, ok = parseVideo(ref); ok {
		return id, true
	}
	id, _, ok = parseQuality(ref)
	return id, ok
}

// job is the video's job, nil when there is none.
func (s *server) job(id string) *queue.Job {
	if j, ok := s.d.Queue.Get(id); ok {
		return &j
	}
	return nil
}

// known is what there is to tell about a video somebody asks for.
type known struct {
	id   string
	item int64      // its library item; 0: it is not in the library
	job  *queue.Job // nil: none
	info *video.Info
	err  error // why there is no info, when it was asked for
}

// look finds out about the video with a valid id. The library and the queue
// answer by themselves: the site is asked only about a video that neither has
// nor is getting.
func (s *server) look(ctx context.Context, id string) (known, *refusal) {
	item, ok, err := s.d.Queue.InLibrary(ctx, id)
	if err != nil {
		return known{}, coreRefusal(id, err)
	}
	k := known{id: id, job: s.job(id)}
	switch {
	case ok:
		k.item = item
	case k.job != nil && k.job.State == queue.StateDone:
		k.item = k.job.LibraryItemID // it got there while the library was asked
	case k.job != nil && active(k.job.State):
	default:
		k.info, k.err = s.d.Videos.Get(ctx, id)
	}
	return k, nil
}

// follow is how the library and the queue have the video now: its library item
// (0: not known to be there) and its job. When the server does not say whether
// the library has it, the job answers alone; without one nothing can be said.
func (s *server) follow(ctx context.Context, id string) (item int64, job *queue.Job, no *refusal) {
	item, _, err := s.d.Queue.InLibrary(ctx, id)
	job = s.job(id)
	if err != nil {
		if refused := coreRefusal(id, err); job == nil {
			return 0, nil, refused
		}
	}
	return item, job, nil
}

// asked is what came of asking for a video: its job or its library item, and
// the key of what to say.
type asked struct {
	job  *queue.Job
	item int64
	key  string
}

// download queues the video with a valid id in the quality of this height, or
// the nearest it has, unless the library or the queue has it already.
func (s *server) download(ctx context.Context, c caller, id string, height int) (asked, *refusal) {
	item, ok, err := s.d.Queue.InLibrary(ctx, id)
	if err != nil {
		return asked{}, coreRefusal(id, err)
	}
	if ok {
		return asked{item: item, key: "card.inLibrary"}, nil
	}
	if j := s.job(id); j != nil && active(j.State) {
		return asked{job: j, key: "run.already"}, nil
	}
	info, err := s.d.Videos.Get(ctx, id)
	if err != nil {
		return asked{}, lookupRefusal(id, err)
	}
	quality, ok := video.Pick(video.Qualities(info), height)
	if !ok {
		return asked{}, &refusal{http.StatusBadGateway, "quality.empty", string(downloader.CodeFormat)}
	}
	wanted := queue.Job{
		VideoID: id, Title: info.Title, Channel: info.ChannelName(), DurationSec: int(info.Duration),
		Image: s.poster(ctx, id), Height: quality.Height, Transcode: quality.Transcode, Size: quality.Size,
		OwnerID: c.user.ID, OwnerUID: c.user.UID, OwnerName: c.user.Name, Lang: c.lang,
	}
	// once the request has ended nobody would hear of the job: none is added
	if err := ctx.Err(); err != nil {
		return asked{}, lookupRefusal(id, err)
	}
	busy := s.d.Queue.Active() > 0
	job, added, err := s.d.Queue.Add(wanted)
	if err != nil {
		return asked{}, queueRefusal(err)
	}
	key := "run.started"
	switch {
	case !added:
		key = "run.already"
	case busy:
		key = "run.queued"
	}
	return asked{job: &job, key: key}, nil
}

// poster is the name of the video's picture in the server's image cache, ""
// when it cannot be put there now. id is valid.
func (s *server) poster(ctx context.Context, id string) string {
	if name := s.remembered(id); name != "" {
		return name
	}
	wait := posterWait
	if end, ok := ctx.Deadline(); ok {
		// the rest is for what comes after the picture
		wait = min(wait, time.Until(end)/2)
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var err error
	// the large picture is not there for every video
	for _, file := range []string{"maxresdefault.jpg", "mqdefault.jpg"} {
		var name string
		name, err = s.d.Core.CacheImage(ctx, "https://i.ytimg.com/vi/"+id+"/"+file)
		if err == nil && name != "" {
			s.remember(id, name)
			return name
		}
	}
	log.Printf("weblink: %s: poster: %v", id, err)
	return ""
}

func (s *server) remembered(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.posters[id]
}

func (s *server) remember(id, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.posters) >= maxPosters {
		clear(s.posters)
	}
	s.posters[id] = name
}
