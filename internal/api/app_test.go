package api

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

func search(q string) string { return "/api/app/search?q=" + url.QueryEscape(q) }

// call is the body of step, run and cancel.
func call(way, ref string) string {
	b, _ := json.Marshal(map[string]any{"way": way, "ref": ref, "kind": "ignored"})
	return string(b)
}

func TestAppInfo(t *testing.T) {
	e := newEnv(t)
	wantBody(t, e.get(anna, "/api/app"), 200, `{"v":1,"ways":[],"search":{"label":"Видео по ссылке"}}`)
	wantBody(t, e.get(bob, "/api/app"), 200, `{"v":1,"ways":[],"search":{"label":"Video from a link"}}`)
}

func TestAppSearch(t *testing.T) {
	e := newEnv(t)
	wantBody(t, e.get(anna, search("https://youtu.be/"+id1)), 200,
		`{"titles":[],"cards":[{"ref":"v:aaaaaaaaaaa","way":"save","label":"Скачать","title":"Title aaaaaaaaaaa",`+
			`"detail":"Channel · 3:32","poster":"/api/images/aaaaaaaaaaa-maxresdefault.jpg"}]}`)
	wantBody(t, e.get(bob, search("https://youtu.be/"+id1)), 200,
		`{"titles":[],"cards":[{"ref":"v:aaaaaaaaaaa","way":"save","label":"Download","title":"Title aaaaaaaaaaa",`+
			`"detail":"Channel · 3:32","poster":"/api/images/aaaaaaaaaaa-maxresdefault.jpg"}]}`)
	for _, q := range []string{"", "a film", id1, "https://example.com/" + id1} {
		wantBody(t, e.get(anna, search(q)), 200, `{"titles":[],"cards":[]}`)
	}
	wantBody(t, e.get(anna, "/api/app/search"), 200, `{"titles":[],"cards":[]}`)

	// a long link, percent-encoded whole
	long := "https://m.youtube.com/watch?app=desktop&v=" + id2 + "&list=PL" + strings.Repeat("x", 900) +
		"&t=1m2s&si=a%2Bb#part"
	target := search(long)
	if !strings.Contains(target, "%26v%3D"+id2) {
		t.Fatalf("not encoded: %s", target)
	}
	got := decode[struct{ Cards []card }](t, e.get(anna, target)).Cards
	if len(got) != 1 || got[0].Ref != "v:"+id2 {
		t.Errorf("cards %+v", got)
	}
}

func TestAppSearchDetail(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		channel  string
		duration float64
		want     string
	}{
		{"Channel", 5, "Channel · 0:05"},
		{"Channel", 0, "Channel"},
		{"", 600.7, "10:00"},
		{"", 4500, "75:00"},
		{"", 0, ""},
	} {
		e.videos.answer(func(id string) (*video.Info, error) {
			return &video.Info{ID: id, Title: "t", Channel: c.channel, Duration: c.duration}, nil
		})
		got := decode[struct{ Cards []card }](t, e.get(anna, search("youtu.be/"+id1))).Cards
		if len(got) != 1 || got[0].Detail != c.want {
			t.Errorf("%q %v: %+v", c.channel, c.duration, got)
		}
	}
}

func TestAppSearchInLibraryAndQueued(t *testing.T) {
	e := newEnv(t, job(id2, anna, queue.StateQueued), job(id3, anna, queue.StateDone))
	e.core.have(id1, 42, "There")
	e.core.have(id3, 43, "There too")
	wantBody(t, e.get(anna, search("youtu.be/"+id1)), 200,
		`{"titles":[],"cards":[{"ref":"v:aaaaaaaaaaa","way":"save","label":"Скачать","title":"There",`+
			`"detail":"Уже в медиатеке","poster":"/api/images/aaaaaaaaaaa-maxresdefault.jpg","libraryItemId":42}]}`)
	wantBody(t, e.get(anna, search("youtu.be/"+id2)), 200,
		`{"titles":[],"cards":[{"ref":"v:bbbbbbbbbbb","way":"save","label":"Скачать","title":"Saved bbbbbbbbbbb",`+
			`"detail":"Saver · 1:01","poster":"/api/images/img-bbbbbbbbbbb",`+
			`"state":{"active":true,"text":"В очереди","cancel":true}}]}`)
	wantBody(t, e.get(bob, search("youtu.be/"+id3)), 200,
		`{"titles":[],"cards":[{"ref":"v:ccccccccccc","way":"save","label":"Download","title":"There too",`+
			`"detail":"Already in the library","poster":"/api/images/img-ccccccccccc","libraryItemId":43,`+
			`"state":{"active":false,"fraction":1,"text":"Done","libraryItemId":43}}]}`)
	if len(e.videos.asked()) > 0 {
		t.Errorf("asked about %v", e.videos.asked())
	}
}

func TestAppSearchError(t *testing.T) {
	e := newEnv(t)
	e.videos.fail(downloader.CodeLive)
	live := "Это прямой эфир: он идёт или ещё не начался. Скачать можно после окончания"
	wantBody(t, e.get(anna, search("youtu.be/"+id1)), 200,
		`{"titles":[],"cards":[{"ref":"v:aaaaaaaaaaa","way":"save","label":"Скачать","title":"Видео aaaaaaaaaaa",`+
			`"detail":"`+live+`"}]}`)
	// its step says why
	wantBody(t, e.post(anna, "/api/app/step", call("save", "v:"+id1)), 422, `{"error":"`+live+`"}`)

	// a video that failed before: its job tells of it
	e = newEnv(t, job(id1, anna, queue.StateError))
	e.videos.fail(downloader.CodeBotCheck)
	wantBody(t, e.get(anna, search("youtu.be/"+id1)), 200,
		`{"titles":[],"cards":[{"ref":"v:aaaaaaaaaaa","way":"save","label":"Скачать","title":"Saved aaaaaaaaaaa",`+
			`"detail":"Saver · 1:01","poster":"/api/images/img-aaaaaaaaaaa",`+
			`"state":{"active":false,"text":"Загрузка остановилась: 5 минут без прогресса"}}]}`)
	wantBody(t, e.post(anna, "/api/app/step", call("save", "v:"+id1)), 503,
		`{"error":"Сайт просит проверку «не робот». Попробуйте позже"}`)

	// without the library's answer nothing can be said
	e.core.failRefs(errCore)
	wantBody(t, e.get(bob, search("youtu.be/"+id1)), 502,
		`{"error":"Could not download the video. The addon's log has the details"}`)
}

func TestAppStepRows(t *testing.T) {
	e := newEnv(t)
	e.videos.answer(func(id string) (*video.Info, error) {
		in := info(id, 2160, 1080)
		in.Formats[1].VCodec = "av01.0"
		return in, nil
	})
	wantBody(t, e.post(anna, "/api/app/step", call("save", "v:"+id1)), 200,
		`{"title":"Качество","rows":[`+
			`{"ref":"q:aaaaaaaaaaa:2160","label":"2160p","detail":"≈ 240 МБ · сервер может перекодировать при просмотре","badges":[],"current":false,"final":true},`+
			`{"ref":"q:aaaaaaaaaaa:1080","label":"1080p","detail":"≈ 240 МБ","badges":[],"current":true,"final":true}`+
			`],"empty":"Подходящих форматов не нашлось"}`)

	e.videos.answer(func(id string) (*video.Info, error) { return &video.Info{ID: id}, nil })
	wantBody(t, e.post(bob, "/api/app/step", call("save", "v:"+id1)), 200,
		`{"title":"Quality","rows":[],"empty":"No suitable formats"}`)
}

func TestAppStepNothingToChoose(t *testing.T) {
	e := newEnv(t, job(id2, anna, queue.StateQueued))
	e.core.have(id1, 42, "There")
	wantBody(t, e.post(anna, "/api/app/step", call("save", "v:"+id1)), 200,
		`{"title":"Качество","rows":[],"empty":"Уже в медиатеке"}`)
	wantBody(t, e.post(anna, "/api/app/step", call("save", "v:"+id2)), 200,
		`{"title":"Качество","rows":[],"empty":"Уже в очереди"}`)
	if len(e.videos.asked()) > 0 {
		t.Errorf("asked about %v", e.videos.asked())
	}
}

func TestAppRun(t *testing.T) {
	e := newEnv(t)
	run := func(id string) string { return call("save", "q:"+id+":720") }
	wantBody(t, e.post(anna, "/api/app/run", run(id1)), 200, `{"done":"Загрузка началась"}`)
	wantBody(t, e.post(anna, "/api/app/run", run(id1)), 200, `{"done":"Уже в очереди"}`)
	wantBody(t, e.post(bob, "/api/app/run", run(id2)), 200, `{"done":"Added to the queue"}`)
	if j, ok := e.q.Get(id2); !ok || j.OwnerUID != "u-bob" || j.Height != 720 || j.Lang != "en" {
		t.Errorf("job %+v", j)
	}

	e.core.have(id3, 42, "There")
	wantBody(t, e.post(bob, "/api/app/run", run(id3)), 200, `{"done":"Already in the library"}`)
	if _, ok := e.q.Get(id3); ok {
		t.Error("what the library has is queued")
	}

	e = newEnv(t)
	e.videos.fail(downloader.CodeUnavailable)
	wantBody(t, e.post(anna, "/api/app/run", run(id1)), 422, `{"error":"Видео недоступно или удалено"}`)
}

func TestAppBadRequest(t *testing.T) {
	e := newEnv(t)
	bad := `{"error":"Неверный запрос"}`
	for route, refs := range map[string][]string{
		"step":   {"", "q:" + id1 + ":1080", id1, "v:", "v:../../etc/ab", "v:" + id1 + ":1080"},
		"run":    {"", "v:" + id1, "q:" + id1 + ":999", "q:../../x:1080"},
		"cancel": {"", id1, "v:--exec=true", "q:" + id1},
	} {
		for _, ref := range refs {
			w := e.post(anna, "/api/app/"+route, call("save", ref))
			if w.Code != 400 || strings.TrimSpace(w.Body.String()) != bad {
				t.Errorf("%s %q: %d %s", route, ref, w.Code, w.Body)
			}
		}
		wantBody(t, e.post(anna, "/api/app/"+route, `{`), 400, bad)
		wantBody(t, e.post(anna, "/api/app/"+route, ""), 400, bad)
	}
	for _, ref := range []string{"", id1, "v:nothing", "q:" + id1 + ":1"} {
		wantBody(t, e.get(anna, "/api/app/state?ref="+url.QueryEscape(ref)), 400, bad)
	}
	if len(e.q.List()) > 0 || len(e.videos.asked()) > 0 {
		t.Errorf("queued %v, asked about %v", e.q.List(), e.videos.asked())
	}
}

func TestAppUnknownWay(t *testing.T) {
	e := newEnv(t)
	for _, route := range []string{"step", "run", "cancel"} {
		for _, way := range []string{"", "watch", "keep"} {
			wantBody(t, e.post(anna, "/api/app/"+route, call(way, "q:"+id1+":720")), 404, `{"error":"Не найдено"}`)
		}
	}
	if len(e.q.List()) > 0 || len(e.videos.asked()) > 0 {
		t.Errorf("queued %v, asked about %v", e.q.List(), e.videos.asked())
	}
}

// TestAppState follows one video from nothing into the library, through a real
// queue held at every step.
func TestAppState(t *testing.T) {
	e := newEnv(t)
	step := func() (reached, release chan struct{}) { return make(chan struct{}), make(chan struct{}) }
	downloading, downloaded := step()
	processing, processed := step()
	importing, imported := step()
	hold := func(ctx context.Context, reached, release chan struct{}) {
		close(reached)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	e.tool.download = func(ctx context.Context, r downloader.DownloadRequest, on func(downloader.Progress)) error {
		// a quarter of the 240 MiB the video takes
		on(downloader.Progress{Format: "v", Done: 60 << 20, Total: 200 << 20})
		hold(ctx, downloading, downloaded)
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.tool.ffmpeg = func() { hold(ctx, processing, processed) }
	e.core.importing = func(ctx context.Context) { hold(ctx, importing, imported) }

	state := func(u addonkit.User, ref, want string) {
		t.Helper()
		wantBody(t, e.get(u, "/api/app/state?ref="+url.QueryEscape(ref)), 200, `{"ways":{"save":`+want+`}}`)
	}
	state(anna, "v:"+id1, `{"active":false}`)
	decode[downloadAnswer](t, e.post(anna, "/api/download", `{"ref":"q:`+id1+`:1080"}`))
	state(anna, "v:"+id1, `{"active":true,"text":"В очереди","cancel":true}`)
	state(bob, "q:"+id1+":720", `{"active":true,"text":"Queued"}`)

	e.run()
	t.Cleanup(cancel) // runs before the worker is waited for
	<-downloading
	state(anna, "q:"+id1+":1080", `{"active":true,"fraction":0.25,"text":"Скачано 25%","cancel":true}`)
	close(downloaded)
	<-processing
	state(admin, "v:"+id1, `{"active":true,"fraction":1,"text":"Собираем файл","cancel":true}`)
	close(processed)
	<-importing
	state(anna, "v:"+id1, `{"active":true,"fraction":1,"text":"Добавляем в медиатеку"}`)
	close(imported)
	eventually(t, "done", func() bool { j, _ := e.q.Get(id1); return j.State == queue.StateDone })
	state(anna, "v:"+id1, `{"active":false,"fraction":1,"text":"Готово","libraryItemId":55}`)
}

func TestAppStateOther(t *testing.T) {
	e := newEnv(t, job(id1, anna, queue.StateError), job(id2, anna, queue.StateDone))
	state := func(id string, status int, want string) {
		t.Helper()
		wantBody(t, e.get(anna, "/api/app/state?ref=v:"+id), status, want)
	}
	state(id1, 200, `{"ways":{"save":{"active":false,"text":"Загрузка остановилась: 5 минут без прогресса"}}}`)
	// in the library without a job
	e.core.have(id3, 43, "t")
	state(id3, 200, `{"ways":{"save":{"active":false,"fraction":1,"text":"Готово","libraryItemId":43}}}`)
	// the done job of a video the library has no more
	state(id2, 200, `{"ways":{"save":{"active":false}}}`)

	// the server does not answer: what the job says; nothing is not claimed
	e.core.failRefs(errCore)
	state(id1, 200, `{"ways":{"save":{"active":false,"text":"Загрузка остановилась: 5 минут без прогресса"}}}`)
	state(id3, 502, `{"error":"Не удалось скачать видео. Подробности — в журнале расширения"}`)
}

func TestAppCancel(t *testing.T) {
	e := newEnv(t, job(id1, anna, queue.StateQueued), job(id2, anna, queue.StateDone), job(id3, anna, queue.StateImporting))
	cancel := func(u addonkit.User, ref string, status int, want string) {
		t.Helper()
		wantBody(t, e.post(u, "/api/app/cancel", call("save", ref)), status, want)
	}
	cancel(bob, "v:"+id1, 403, `{"error":"Only whoever started it or an administrator can do this"}`)
	cancel(anna, "q:"+id1+":720", 200, `{"done":"Загрузка отменена"}`)
	cancel(anna, "v:"+id1, 200, `{"done":"Нечего отменять"}`)
	// a finished download stays in the list
	cancel(anna, "v:"+id2, 200, `{"done":"Нечего отменять"}`)
	cancel(bob, "v:"+id2, 200, `{"done":"Nothing to cancel"}`)
	cancel(anna, "v:"+id3, 409, `{"error":"Видео уже добавляется в медиатеку"}`)
	var left []string
	for _, j := range e.q.List() {
		left = append(left, j.VideoID)
	}
	slices.Sort(left)
	if !slices.Equal(left, []string{id2, id3}) {
		t.Errorf("jobs left %v", left)
	}

	e = newEnv(t, job(id1, anna, queue.StateError))
	cancel(anna, "v:"+id1, 200, `{"done":"Нечего отменять"}`)
	if _, ok := e.q.Get(id1); !ok {
		t.Error("a failed job was removed")
	}
}
