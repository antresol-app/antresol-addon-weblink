package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
)

const (
	slowRu = "Поиск видео занимает слишком долго. Попробуйте ещё раз чуть позже"
	slowEn = "Looking up the video is taking too long. Try again in a moment"
)

// TestDeadline: the core gives a request up after 60 s; whatever is asked on
// the way gets less.
func TestDeadline(t *testing.T) {
	e := newEnv(t)
	left := map[string]time.Duration{}
	note := func(who string) func(context.Context) error {
		return func(ctx context.Context) error {
			if end, ok := ctx.Deadline(); ok {
				left[who] = time.Until(end)
			}
			return nil
		}
	}
	e.core.refsWait, e.videos.wait, e.core.imageWait = note("library"), note("video"), note("poster")
	decode[lookupAnswer](t, e.get(anna, lookup(id1)))
	for _, who := range []string{"library", "video"} {
		if d := left[who]; d <= 45*time.Second || d > 50*time.Second {
			t.Errorf("the %s question has %s", who, d)
		}
	}
	if d := left["poster"]; d <= 0 || d > posterWait {
		t.Errorf("the poster has %s", d)
	}
}

func TestSlowLookup(t *testing.T) {
	e := newEnv(t)
	e.videos.wait = untilGivenUp
	e.within(100 * time.Millisecond)
	begun := time.Now()
	wantBody(t, e.get(anna, lookup(id1)), 502, `{"code":"stalled","error":"`+slowRu+`"}`)
	// the app gets its card, with the reason
	wantBody(t, e.get(bob, search("youtu.be/"+id1)), 200,
		`{"titles":[],"cards":[{"ref":"v:aaaaaaaaaaa","way":"save","label":"Download","title":"Video aaaaaaaaaaa",`+
			`"detail":"`+slowEn+`"}]}`)
	wantBody(t, e.post(anna, "/api/app/step", call("save", "v:"+id1)), 502, `{"error":"`+slowRu+`"}`)
	wantBody(t, e.post(anna, "/api/download", `{"ref":"q:`+id1+`:1080"}`), 502,
		`{"code":"stalled","error":"`+slowRu+`"}`)
	wantBody(t, e.post(bob, "/api/app/run", call("save", "q:"+id1+":1080")), 502, `{"error":"`+slowEn+`"}`)
	if took := time.Since(begun); took > 2*time.Second {
		t.Errorf("five requests took %s", took)
	}
	if jobs := e.q.List(); len(jobs) > 0 {
		t.Errorf("queued %v", jobs)
	}

	// a failed job still tells of its video
	e = newEnv(t, job(id1, anna, queue.StateError))
	e.videos.wait = untilGivenUp
	e.within(100 * time.Millisecond)
	w := e.get(anna, lookup(id1))
	v := decode[lookupAnswer](t, w).Video
	if v.Title != "Saved "+id1 || v.Job == nil || !strings.Contains(w.Body.String(), `"qualities":[]`) {
		t.Errorf("video %+v in %s", v, w.Body)
	}
}

func TestSlowLibrary(t *testing.T) {
	e := newEnv(t, job(id2, anna, queue.StateQueued))
	e.core.refsWait = untilGivenUp
	e.within(100 * time.Millisecond)
	wantBody(t, e.get(anna, lookup(id1)), 502, `{"error":"`+slowRu+`"}`)
	wantBody(t, e.get(bob, search("youtu.be/"+id1)), 502, `{"error":"`+slowEn+`"}`)
	wantBody(t, e.post(anna, "/api/download", `{"ref":"q:`+id1+`:1080"}`), 502, `{"error":"`+slowRu+`"}`)
	wantBody(t, e.get(anna, "/api/app/state?ref=v:"+id1), 502, `{"error":"`+slowRu+`"}`)
	// a job answers for itself
	wantBody(t, e.get(anna, "/api/app/state?ref=v:"+id2), 200,
		`{"ways":{"save":{"active":true,"text":"В очереди","cancel":true}}}`)
	if len(e.q.List()) != 1 || len(e.videos.asked()) > 0 {
		t.Errorf("queued %v, asked about %v", e.q.List(), e.videos.asked())
	}
}

// A slow picture takes neither the video's answer nor its download with it.
func TestSlowPoster(t *testing.T) {
	e := newEnv(t)
	e.core.imageWait = untilGivenUp
	e.within(400 * time.Millisecond)
	begun := time.Now()
	w := e.get(anna, lookup(id1))
	if v := decode[lookupAnswer](t, w).Video; len(v.Qualities) != 2 || v.Poster != "" {
		t.Errorf("video %+v", v)
	}
	got := decode[downloadAnswer](t, e.post(anna, "/api/download", `{"ref":"q:`+id1+`:1080"}`))
	if got.Job == nil || got.Job.Poster != "" {
		t.Errorf("answer %+v", got)
	}
	if j, ok := e.q.Get(id1); !ok || j.Image != "" {
		t.Errorf("job %+v, %v", j, ok)
	}
	if took := time.Since(begun); took > 2*time.Second {
		t.Errorf("two requests took %s", took)
	}
}

// Nobody is told of a job added after the request was given up: none is added.
func TestDownloadAfterTheRequestEnded(t *testing.T) {
	for _, during := range []string{"video", "poster"} {
		t.Run(during, func(t *testing.T) {
			e := newEnv(t)
			ctx, gone := context.WithCancel(context.Background())
			defer gone()
			// the proxy gives the request up while this question is answered
			leave := func(asking context.Context) error {
				gone()
				return untilGivenUp(asking)
			}
			if during == "video" {
				e.videos.wait = func(asking context.Context) error {
					_ = leave(asking)
					return nil // the answer comes all the same
				}
			} else {
				e.core.imageWait = leave
			}
			r := e.request(&anna, "POST", "/api/download", `{"ref":"q:`+id1+`:1080"}`)
			e.h.ServeHTTP(httptest.NewRecorder(), r.WithContext(ctx))
			if jobs := e.q.List(); len(jobs) > 0 {
				t.Errorf("queued %+v", jobs)
			}
			if len(e.videos.asked()) > 1 {
				t.Errorf("asked about %v", e.videos.asked())
			}
		})
	}
}

// The time to answer running out counts as the request having ended.
func TestDownloadOutOfTime(t *testing.T) {
	e := newEnv(t)
	e.within(50 * time.Millisecond)
	e.videos.wait = func(ctx context.Context) error {
		_ = untilGivenUp(ctx)
		return nil // the answer comes, too late
	}
	wantBody(t, e.post(anna, "/api/download", `{"ref":"q:`+id1+`:1080"}`), 502,
		`{"code":"stalled","error":"`+slowRu+`"}`)
	if jobs := e.q.List(); len(jobs) > 0 {
		t.Errorf("queued %+v", jobs)
	}
}
