package api

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antresol-app/antresol/addonkit"
)

// routes are every route of the API, with a request each takes.
var routes = []struct{ method, target, body string }{
	{"GET", "/api/me", ""},
	{"GET", "/api/lookup?q=youtu.be/" + id1, ""},
	{"POST", "/api/download", `{"ref":"q:` + id1 + `:1080"}`},
	{"GET", "/api/jobs", ""},
	{"GET", "/api/jobs/" + id2, ""},
	{"DELETE", "/api/jobs/" + id2, ""},
	{"POST", "/api/jobs/" + id2 + "/retry", `{}`},
	{"GET", "/api/app", ""},
	{"GET", "/api/app/search?q=youtu.be/" + id1, ""},
	{"POST", "/api/app/step", `{"way":"save","ref":"v:` + id1 + `"}`},
	{"POST", "/api/app/run", `{"way":"save","ref":"q:` + id1 + `:1080"}`},
	{"GET", "/api/app/state?ref=v:" + id1, ""},
	{"POST", "/api/app/cancel", `{"way":"save","ref":"v:` + id2 + `"}`},
	// what is not a route tells a stranger nothing either
	{"GET", "/api/nothing", ""},
}

func TestGate(t *testing.T) {
	refused := []struct {
		name string
		user *addonkit.User
		text string // the answer's error
		code string // the web routes' code
	}{
		// without a profile the server's language, and nothing about kids
		{"no header", nil, "Access denied", ""},
		{"kid", &kid, "Недоступно в детском профиле", "forbidden.kid"},
		{"age limit", &limited, "Not available for a profile with an age limit", "forbidden.limit"},
		{"kid who is an admin", &addonkit.User{ID: 2, UID: "x", IsKid: true, IsAdmin: true, Lang: "ru"},
			"Недоступно в детском профиле", "forbidden.kid"},
	}
	for _, who := range refused {
		t.Run(who.name, func(t *testing.T) {
			e := newEnv(t)
			for _, route := range routes {
				want := `{"error":"` + who.text + `"}`
				if who.code != "" && !strings.HasPrefix(route.target, "/api/app") {
					want = `{"code":"` + who.code + `","error":"` + who.text + `"}`
				}
				w := e.send(who.user, route.method, route.target, route.body)
				if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusForbidden || got != want {
					t.Errorf("%s %s: %d %s, want 403 %s", route.method, route.target, w.Code, got, want)
				}
			}
			if jobs := e.q.List(); len(jobs) > 0 || len(e.videos.asked()) > 0 || len(e.core.asked()) > 0 {
				t.Errorf("a refused request did something: jobs %v, lookups %v", jobs, e.videos.asked())
			}
		})
	}

	t.Run("broken header", func(t *testing.T) {
		e := newEnv(t)
		// the last two are JSON that names nobody
		for _, header := range []string{`{"isAdmin":`, `null`, `{}`} {
			for _, route := range routes {
				r := httptest.NewRequest(route.method, route.target, strings.NewReader(route.body))
				r.Header.Set(addonkit.UserHeader, header)
				w := httptest.NewRecorder()
				e.h.ServeHTTP(w, r)
				if w.Code != http.StatusForbidden {
					t.Errorf("%s, %s %s: %d", header, route.method, route.target, w.Code)
				}
			}
		}
	})

	t.Run("unsigned while the server signs", func(t *testing.T) {
		e := newEnv(t)
		t.Setenv(addonkit.UserKeyEnv, "key")
		t.Setenv(addonkit.AcceptUnsignedEnv, "off")
		if w := e.get(admin, "/api/me"); w.Code != http.StatusForbidden {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	})

	t.Run("signed", func(t *testing.T) {
		e := newEnv(t)
		t.Setenv(addonkit.UserKeyEnv, "key")
		r := e.request(&anna, "GET", "/api/me", "")
		r.Header.Set(addonkit.UserSigHeader, addonkit.SignUser("key", r.Header.Get(addonkit.UserHeader), time.Now()))
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		wantBody(t, w, 200, `{"allowed":true}`)
	})

	limitedAdmin := admin
	limitedAdmin.MaxRating = "16+"
	for name, user := range map[string]addonkit.User{"adult": anna, "admin with an age limit": limitedAdmin} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			for _, route := range routes {
				if w := e.send(&user, route.method, route.target, route.body); w.Code == http.StatusForbidden {
					t.Errorf("%s %s: 403 %s", route.method, route.target, w.Body)
				}
			}
		})
	}
}

// A request whose profile cannot be taken, because the header is missing or
// broken or its signature wrong, stale or missing, is refused without a word
// about kids, and the log tells of it once, without the header or the key.
func TestGateUnknownProfile(t *testing.T) {
	var logged bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(old) })

	for locale, text := range map[string]string{"ru": "Доступ запрещён", "en": "Access denied"} {
		e := newEnv(t)
		e.h = New(Deps{Queue: e.q, Videos: e.videos, Core: e.core, Locale: locale})
		t.Setenv(addonkit.UserKeyEnv, "the-secret-key")
		t.Setenv(addonkit.AcceptUnsignedEnv, "off")
		const header = `{"id":1,"uid":"u-admin","name":"Root","lang":"ru","isAdmin":true}`
		stale := addonkit.SignUser("the-secret-key", header, time.Now().Add(-time.Hour))
		forged := addonkit.SignUser("another-key", header, time.Now())
		logged.Reset()
		for range 2 {
			for _, c := range []struct{ header, signature string }{
				{"", ""}, {header, ""}, {header, stale}, {header, forged}, {`{"isAdmin":`, ""}, {`{}`, ""},
			} {
				for _, target := range []string{"/api/me", "/api/app", "/api/jobs"} {
					r := httptest.NewRequest("GET", target, nil)
					if c.header != "" {
						r.Header.Set(addonkit.UserHeader, c.header)
					}
					if c.signature != "" {
						r.Header.Set(addonkit.UserSigHeader, c.signature)
					}
					w := httptest.NewRecorder()
					e.h.ServeHTTP(w, r)
					wantBody(t, w, 403, `{"error":"`+text+`"}`)
				}
			}
		}
		got := logged.String()
		if strings.Count(got, "\n") != 1 || !strings.Contains(got, "user header") {
			t.Errorf("%s: the log says %q, want one line about the user header", locale, got)
		}
		for _, secret := range []string{"the-secret-key", "u-admin", "Root", stale, forged} {
			if strings.Contains(got, secret) {
				t.Errorf("the log holds %q", secret)
			}
		}
	}
}

func TestMe(t *testing.T) {
	e := newEnv(t)
	wantBody(t, e.get(anna, "/api/me"), 200, `{"allowed":true}`)
}

func TestUnknownRoute(t *testing.T) {
	e := newEnv(t)
	wantBody(t, e.get(anna, "/api/nothing"), 404, `{"error":"Не найдено"}`)
	wantBody(t, e.post(bob, "/api/me", `{}`), 404, `{"error":"Not found"}`)
}

func TestLanguage(t *testing.T) {
	e := newEnv(t)
	// a profile without a language gets the server's
	silent := anna
	silent.Lang = ""
	wantBody(t, e.get(silent, "/api/nothing"), 404, `{"error":"Not found"}`)
	// any language but English reads Russian
	german := anna
	german.Lang = "de"
	wantBody(t, e.get(german, "/api/nothing"), 404, `{"error":"Не найдено"}`)
}
