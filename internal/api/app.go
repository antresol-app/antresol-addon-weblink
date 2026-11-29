package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/antresol-app/antresol-addon-weblink/internal/link"
	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

// The app protocol: a native app's search shows a card for what was typed,
// offers the rows of a step, starts one and asks how far it is. Every label
// comes from here, in the profile's language, and a ref is the app's to hand
// back, not to read.
//
//	GET  /api/app                 what is offered: a search
//	GET  /api/app/search?q=       the cards for a text ({titles, cards})
//	POST /api/app/step {way,ref}  the qualities of a card's video
//	POST /api/app/run {way,ref}   download a row ({done})
//	GET  /api/app/state?ref=      how it is doing ({ways})
//	POST /api/app/cancel {way,ref} stop it ({done})

const (
	// appVersion is the protocol's version.
	appVersion = 1
	// way is the one thing a card does: download to the server.
	way = "save"
)

func (s *server) app(route func(string, handler)) {
	route("GET /api/app", s.appInfo)
	route("GET /api/app/search", s.appSearch)
	route("POST /api/app/step", s.appStep)
	route("POST /api/app/run", s.appRun)
	route("GET /api/app/state", s.appState)
	route("POST /api/app/cancel", s.appCancel)
}

// appInfo offers the search alone: no way of a title's page.
func (s *server) appInfo(w http.ResponseWriter, _ *http.Request, c caller) {
	type searchInfo struct {
		Label string `json:"label"`
	}
	addonkit.WriteJSON(w, http.StatusOK, struct {
		V      int        `json:"v"`
		Ways   []struct{} `json:"ways"`
		Search searchInfo `json:"search"`
	}{appVersion, []struct{}{}, searchInfo{c.t("search.label")}})
}

// appSearch answers a link with its video's card, anything else with nothing.
func (s *server) appSearch(w http.ResponseWriter, r *http.Request, c caller) {
	cards := []card{}
	if id, ok := link.Parse(r.URL.Query().Get("q")); ok {
		k, no := s.look(r.Context(), id)
		if no != nil {
			c.refuse(w, r, no)
			return
		}
		cards = append(cards, s.card(r.Context(), c, k))
	}
	addonkit.WriteJSON(w, http.StatusOK, struct {
		Titles []struct{} `json:"titles"`
		Cards  []card     `json:"cards"`
	}{[]struct{}{}, cards})
}

// readCall is the ref of a step, run or cancel body; false: the answer is
// written.
func readCall(w http.ResponseWriter, r *http.Request, c caller) (ref string, ok bool) {
	var in struct {
		Way string `json:"way"`
		Ref string `json:"ref"`
	}
	body, ok := readBody(w, r)
	if !ok || json.Unmarshal(body, &in) != nil {
		c.refuse(w, r, badRequest)
		return "", false
	}
	if in.Way != way {
		c.refuse(w, r, notFound)
		return "", false
	}
	return in.Ref, true
}

// appStep lists the qualities of a card's video; none when there is nothing to
// choose, and says why.
func (s *server) appStep(w http.ResponseWriter, r *http.Request, c caller) {
	ref, ok := readCall(w, r, c)
	if !ok {
		return
	}
	id, ok := parseVideo(ref)
	if !ok {
		c.refuse(w, r, badRequest)
		return
	}
	k, no := s.look(r.Context(), id)
	if no == nil && k.err != nil {
		no = lookupRefusal(id, k.err)
	}
	if no != nil {
		c.refuse(w, r, no)
		return
	}
	out := step{Title: c.t("quality.title"), Rows: []row{}, Empty: c.t("quality.empty")}
	switch {
	case k.item > 0:
		out.Empty = c.t("card.inLibrary")
	case k.info == nil: // it is being downloaded
		out.Empty = c.t("run.already")
	default:
		for _, q := range qualityViews(c, id, video.Qualities(k.info)) {
			out.Rows = append(out.Rows, row{Ref: q.Ref, Label: q.Label, Detail: q.Detail, Badges: []string{},
				Current: q.Default, Final: true})
		}
	}
	addonkit.WriteJSON(w, http.StatusOK, out)
}

// appRun downloads a row of a step.
func (s *server) appRun(w http.ResponseWriter, r *http.Request, c caller) {
	ref, ok := readCall(w, r, c)
	if !ok {
		return
	}
	id, height, ok := parseQuality(ref)
	if !ok {
		c.refuse(w, r, badRequest)
		return
	}
	got, no := s.download(r.Context(), c, id, height)
	if no != nil {
		c.refuse(w, r, no)
		return
	}
	addonkit.WriteJSON(w, http.StatusOK, map[string]string{"done": c.t(got.key)})
}

// appState tells how the video of a ref is doing.
func (s *server) appState(w http.ResponseWriter, r *http.Request, c caller) {
	id, ok := parseRef(r.URL.Query().Get("ref"))
	if !ok {
		c.refuse(w, r, badRequest)
		return
	}
	item, job, no := s.follow(r.Context(), id)
	if no != nil {
		c.refuse(w, r, no)
		return
	}
	addonkit.WriteJSON(w, http.StatusOK, map[string]any{"ways": map[string]wayState{way: c.wayState(job, item)}})
}

// appCancel stops a download that has yet to end; a finished one stays in the
// list.
func (s *server) appCancel(w http.ResponseWriter, r *http.Request, c caller) {
	ref, ok := readCall(w, r, c)
	if !ok {
		return
	}
	id, ok := parseRef(ref)
	if !ok {
		c.refuse(w, r, badRequest)
		return
	}
	done := "cancel.done"
	// the queue decides whether there is something to stop: the job may end at
	// any moment, and an ended one stays
	switch _, err := s.d.Queue.CancelActive(id, c.actor()); {
	case errors.Is(err, queue.ErrNotFound), errors.Is(err, queue.ErrEnded):
		done = "cancel.nothing"
	case err != nil:
		c.refuse(w, r, queueRefusal(err))
		return
	}
	addonkit.WriteJSON(w, http.StatusOK, map[string]string{"done": c.t(done)})
}
