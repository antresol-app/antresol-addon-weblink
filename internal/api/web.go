package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/antresol-app/antresol-addon-weblink/internal/link"
	"github.com/antresol-app/antresol/addonkit"
)

// web adds the web part's routes; the app reaches them as
// /api/addons/weblink/x/….
func (s *server) web(route func(string, handler)) {
	route("GET /api/me", s.me)
	route("GET /api/lookup", s.lookup)
	route("POST /api/download", s.start)
	route("GET /api/jobs", s.jobs)
	route("GET /api/jobs/{id}", s.oneJob)
	route("DELETE /api/jobs/{id}", s.remove)
	route("POST /api/jobs/{id}/retry", s.retry)
}

// me tells that the addon is for this profile: the gate has let it through.
func (s *server) me(w http.ResponseWriter, _ *http.Request, _ caller) {
	addonkit.WriteJSON(w, http.StatusOK, map[string]bool{"allowed": true})
}

// lookup tells about the video the text links to; a text that is no link has
// none.
func (s *server) lookup(w http.ResponseWriter, r *http.Request, c caller) {
	id, ok := link.Parse(r.URL.Query().Get("q"))
	if !ok {
		addonkit.WriteJSON(w, http.StatusOK, map[string]any{"video": nil})
		return
	}
	k, no := s.look(r.Context(), id)
	// a video with a job is told of, whatever the site says now
	if no == nil && k.err != nil && k.job == nil {
		no = lookupRefusal(id, k.err)
	}
	if no != nil {
		c.refuse(w, r, no)
		return
	}
	addonkit.WriteJSON(w, http.StatusOK, map[string]any{"video": s.videoView(r.Context(), c, k)})
}

// start downloads the quality a ref names.
func (s *server) start(w http.ResponseWriter, r *http.Request, c caller) {
	var in struct {
		Ref string `json:"ref"`
	}
	body, ok := readBody(w, r)
	if !ok || json.Unmarshal(body, &in) != nil {
		c.refuse(w, r, badRequest)
		return
	}
	id, height, ok := parseQuality(in.Ref)
	if !ok {
		c.refuse(w, r, badRequest)
		return
	}
	got, no := s.download(r.Context(), c, id, height)
	if no != nil {
		c.refuse(w, r, no)
		return
	}
	out := map[string]any{"message": c.t(got.key)}
	if got.job != nil {
		out["job"] = s.jobView(c, *got.job)
	} else {
		out["libraryItemId"] = got.item
	}
	addonkit.WriteJSON(w, http.StatusOK, out)
}

// jobs lists the caller's jobs, an admin's list being everybody's.
func (s *server) jobs(w http.ResponseWriter, _ *http.Request, c caller) {
	out := struct {
		Jobs   []jobView `json:"jobs"`
		Active int       `json:"active"`
	}{Jobs: []jobView{}}
	for _, j := range s.d.Queue.List() {
		if !c.may(j) {
			continue
		}
		out.Jobs = append(out.Jobs, s.jobView(c, j))
		if active(j.State) {
			out.Active++
		}
	}
	addonkit.WriteJSON(w, http.StatusOK, out)
}

// oneJob tells how one video is doing, whoever asked for it.
func (s *server) oneJob(w http.ResponseWriter, r *http.Request, c caller) {
	id := r.PathValue("id")
	if !link.ValidID(id) {
		c.refuse(w, r, badRequest)
		return
	}
	item, job, no := s.follow(r.Context(), id)
	if no != nil {
		c.refuse(w, r, no)
		return
	}
	var out struct {
		Job           *jobView `json:"job"`
		LibraryItemID int64    `json:"libraryItemId,omitempty"`
	}
	if job != nil {
		v := s.jobView(c, *job)
		out.Job, out.LibraryItemID = &v, job.LibraryItemID
	}
	if item > 0 {
		out.LibraryItemID = item
	}
	addonkit.WriteJSON(w, http.StatusOK, out)
}

// remove cancels a job that has yet to end, or takes a finished one off the
// list.
func (s *server) remove(w http.ResponseWriter, r *http.Request, c caller) {
	id := r.PathValue("id")
	if !link.ValidID(id) {
		c.refuse(w, r, badRequest)
		return
	}
	was, err := s.d.Queue.Cancel(id, c.actor())
	if err != nil {
		c.refuse(w, r, queueRefusal(err))
		return
	}
	key := "removed"
	if active(was.State) {
		key = "cancel.done"
	}
	addonkit.WriteJSON(w, http.StatusOK, map[string]string{"done": c.t(key)})
}

// retry queues a failed job again.
func (s *server) retry(w http.ResponseWriter, r *http.Request, c caller) {
	id := r.PathValue("id")
	body, ok := readBody(w, r)
	// nothing is asked in the body, but what is there has to be JSON
	if !ok || !link.ValidID(id) || len(bytes.TrimSpace(body)) > 0 && !json.Valid(body) {
		c.refuse(w, r, badRequest)
		return
	}
	job, err := s.d.Queue.Retry(id, c.actor())
	if err != nil {
		c.refuse(w, r, queueRefusal(err))
		return
	}
	addonkit.WriteJSON(w, http.StatusOK, map[string]any{"job": s.jobView(c, job)})
}

// readBody is the request's body; false when it cannot be read or is too long.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	return b, err == nil
}
