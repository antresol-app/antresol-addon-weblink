package api

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

type lookupAnswer struct {
	Video *videoView `json:"video"`
}

type jobsAnswer struct {
	Jobs   []jobView `json:"jobs"`
	Active int       `json:"active"`
}

type downloadAnswer struct {
	Job           *jobView `json:"job"`
	LibraryItemID int64    `json:"libraryItemId"`
	Message       string   `json:"message"`
}

func lookup(id string) string {
	return "/api/lookup?q=" + url.QueryEscape("https://www.youtube.com/watch?v="+id)
}

func TestLookupNotLink(t *testing.T) {
	e := newEnv(t)
	for _, q := range []string{"", "a film", id1, "https://example.com/watch?v=" + id1, "youtube.com/watch?v=../../x"} {
		wantBody(t, e.get(anna, "/api/lookup?q="+url.QueryEscape(q)), 200, `{"video":null}`)
	}
	wantBody(t, e.get(anna, "/api/lookup"), 200, `{"video":null}`)
	if len(e.videos.asked()) > 0 || len(e.core.asked()) > 0 {
		t.Errorf("asked about %v, pictures %v", e.videos.asked(), e.core.asked())
	}
}

func TestLookupVideo(t *testing.T) {
	e := newEnv(t)
	e.videos.answer(func(id string) (*video.Info, error) { return info(id, 1080), nil })
	w := e.get(anna, lookup(id1))
	wantBody(t, w, 200, `{"video":{"id":"aaaaaaaaaaa","title":"Title aaaaaaaaaaa","channel":"Channel","durationSec":212,`+
		`"poster":"/api/images/aaaaaaaaaaa-maxresdefault.jpg","qualities":[`+
		`{"ref":"q:aaaaaaaaaaa:1080","height":1080,"label":"1080p","detail":"≈ 240 МБ","sizeBytes":251658240,"transcode":false,"default":true}`+
		`]}}`)
	if got := e.videos.asked(); !slices.Equal(got, []string{id1}) {
		t.Errorf("asked about %v", got)
	}
	if got := e.core.asked(); !slices.Equal(got, []string{"https://i.ytimg.com/vi/aaaaaaaaaaa/maxresdefault.jpg"}) {
		t.Errorf("pictures %v", got)
	}
	if jobs := e.q.List(); len(jobs) > 0 {
		t.Errorf("a lookup queued %v", jobs)
	}
}

func TestLookupQualities(t *testing.T) {
	e := newEnv(t)
	e.videos.answer(func(id string) (*video.Info, error) {
		in := info(id, 2160, 1080)
		in.Formats[1].VCodec = "vp9"
		return in, nil
	})
	got := decode[lookupAnswer](t, e.get(bob, lookup(id1))).Video.Qualities
	want := []qualityView{
		{Ref: "q:" + id1 + ":2160", Height: 2160, Label: "2160p", SizeBytes: 240 << 20, Transcode: true,
			Detail: "≈ 240 MB · the server may transcode it while you watch"},
		{Ref: "q:" + id1 + ":1080", Height: 1080, Label: "1080p", SizeBytes: 240 << 20, Default: true, Detail: "≈ 240 MB"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("qualities %+v\nwant      %+v", got, want)
	}

	// a video that tells nothing of its sizes
	e.videos.answer(func(id string) (*video.Info, error) {
		return &video.Info{ID: id, Formats: []video.Format{{ID: "18", VCodec: "vp9", ACodec: "opus", Width: 640, Height: 360}}}, nil
	})
	v := decode[lookupAnswer](t, e.get(anna, lookup(id2))).Video
	if v.Title != "Видео "+id2 || len(v.Qualities) != 1 ||
		v.Qualities[0].Detail != "сервер может перекодировать при просмотре" {
		t.Errorf("video %+v", v)
	}

	// and one without any format to offer: an empty list, not null
	e.videos.answer(func(id string) (*video.Info, error) { return &video.Info{ID: id, Title: "t"}, nil })
	if w := e.get(anna, lookup(id3)); !strings.Contains(w.Body.String(), `"qualities":[]`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestLookupInLibrary(t *testing.T) {
	e := newEnv(t)
	e.core.have(id1, 42, "In the library")
	wantBody(t, e.get(anna, lookup(id1)), 200, `{"video":{"id":"aaaaaaaaaaa","title":"In the library","channel":"","durationSec":0,`+
		`"poster":"/api/images/aaaaaaaaaaa-maxresdefault.jpg","qualities":[],"libraryItemId":42}}`)

	// what the job of it knows is told too
	e = newEnv(t, job(id1, anna, queue.StateDone))
	e.core.have(id1, 42, "In the library")
	v := decode[lookupAnswer](t, e.get(anna, lookup(id1))).Video
	if v.Title != "In the library" || v.Channel != "Saver" || v.DurationSec != 61 || v.LibraryItemID != 42 ||
		len(v.Qualities) != 0 || v.Job == nil || v.Job.State != queue.StateDone {
		t.Errorf("video %+v, job %+v", v, v.Job)
	}
	if len(e.videos.asked()) > 0 {
		t.Errorf("asked about %v", e.videos.asked())
	}

	// an item that cannot be read does not hide that the video is there
	e = newEnv(t)
	e.core.refs[queue.Ref(id1)] = 77
	v = decode[lookupAnswer](t, e.get(anna, lookup(id1))).Video
	if v.Title != "Видео "+id1 || v.LibraryItemID != 77 {
		t.Errorf("video %+v", v)
	}
}

func TestLookupQueued(t *testing.T) {
	e := newEnv(t, job(id1, bob, queue.StateQueued))
	wantBody(t, e.get(anna, lookup(id1)), 200, `{"video":{"id":"aaaaaaaaaaa","title":"Saved aaaaaaaaaaa","channel":"Saver","durationSec":61,`+
		`"poster":"/api/images/img-aaaaaaaaaaa","qualities":[],`+
		`"job":{"id":"aaaaaaaaaaa","title":"Saved aaaaaaaaaaa","channel":"Saver","durationSec":61,"poster":"/api/images/img-aaaaaaaaaaa",`+
		`"height":720,"state":"queued","fraction":0,"text":"В очереди","canCancel":false,"canRetry":false,"canRemove":false,`+
		`"createdAt":"2026-03-01T12:00:00Z"}}}`)
	if len(e.videos.asked()) > 0 || len(e.core.asked()) > 0 {
		t.Errorf("asked about %v, pictures %v", e.videos.asked(), e.core.asked())
	}
}

func TestLookupFailedJob(t *testing.T) {
	e := newEnv(t, job(id1, anna, queue.StateError))
	v := decode[lookupAnswer](t, e.get(anna, lookup(id1))).Video
	if v.Title != "Title "+id1 || len(v.Qualities) != 2 || v.Job == nil || v.Job.State != queue.StateError || !v.Job.CanRetry {
		t.Errorf("video %+v, job %+v", v, v.Job)
	}
	if v.Poster != "/api/images/img-"+id1 {
		t.Errorf("poster %q", v.Poster)
	}

	// the video cannot be asked about: the job still tells of it
	e.videos.fail(downloader.CodeUnavailable)
	w := e.get(anna, lookup(id1))
	v = decode[lookupAnswer](t, w).Video
	if v.Title != "Saved "+id1 || v.Channel != "Saver" || v.DurationSec != 61 || v.Job == nil ||
		!strings.Contains(w.Body.String(), `"qualities":[]`) {
		t.Errorf("video %+v in %s", v, w.Body)
	}
}

func TestLookupErrorStatus(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		code   downloader.Code
		status int
		text   string
	}{
		{downloader.CodeUnavailable, 422, "Видео недоступно или удалено"},
		{downloader.CodeSignIn, 422, "Для этого видео нужен вход или подтверждение возраста"},
		{downloader.CodeLive, 422, "Это прямой эфир: он идёт или ещё не начался. Скачать можно после окончания"},
		{downloader.CodeBotCheck, 503, "Сайт просит проверку «не робот». Попробуйте позже"},
		// the tool's own limit for a question: no download has stopped
		{downloader.CodeStalled, 502, "Поиск видео занимает слишком долго. Попробуйте ещё раз чуть позже"},
		{downloader.CodeFormat, 502, "Не удалось скачать видео. Подробности — в журнале расширения"},
		{downloader.CodeOther, 502, "Не удалось скачать видео. Подробности — в журнале расширения"},
	} {
		e.videos.fail(c.code)
		wantBody(t, e.get(anna, lookup(id1)), c.status, `{"code":"`+string(c.code)+`","error":"`+c.text+`"}`)
	}
	// anything else is any other failure; what it says stays in the log
	e.videos.answer(func(string) (*video.Info, error) { return nil, errors.New("secret detail") })
	wantBody(t, e.get(bob, lookup(id1)), 502,
		`{"code":"other","error":"Could not download the video. The addon's log has the details"}`)

	e.core.failRefs(errCore)
	wantBody(t, e.get(bob, lookup(id1)), 502, `{"error":"Could not download the video. The addon's log has the details"}`)
}

func TestPoster(t *testing.T) {
	e := newEnv(t)
	e.core.imageErr = func(url string) error {
		if strings.HasSuffix(url, "maxresdefault.jpg") {
			return errCore
		}
		return nil
	}
	for range 2 {
		v := decode[lookupAnswer](t, e.get(anna, lookup(id1))).Video
		if v.Poster != "/api/images/aaaaaaaaaaa-mqdefault.jpg" {
			t.Errorf("poster %q", v.Poster)
		}
	}
	// the name that was found is remembered
	want := []string{
		"https://i.ytimg.com/vi/aaaaaaaaaaa/maxresdefault.jpg",
		"https://i.ytimg.com/vi/aaaaaaaaaaa/mqdefault.jpg",
	}
	if got := e.core.asked(); !slices.Equal(got, want) {
		t.Errorf("pictures %v", got)
	}

	// no picture at all: none is named, and the next one asks again
	e.core.imageErr = func(string) error { return errCore }
	for range 2 {
		if w := e.get(anna, lookup(id2)); w.Code != 200 || strings.Contains(w.Body.String(), "poster") {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	}
	if got := len(e.core.asked()); got != 6 {
		t.Errorf("%d pictures asked for", got)
	}
}

func TestDownload(t *testing.T) {
	e := newEnv(t)
	got := decode[downloadAnswer](t, e.post(anna, "/api/download", `{"ref":"q:`+id1+`:720","other":1}`))
	if got.Message != "Загрузка началась" || got.LibraryItemID != 0 || got.Job == nil {
		t.Fatalf("answer %+v", got)
	}
	if j := got.Job; j.ID != id1 || j.Height != 720 || j.State != queue.StateQueued || !j.CanCancel || j.Owner != "" {
		t.Errorf("job %+v", j)
	}
	j, ok := e.q.Get(id1)
	if !ok {
		t.Fatal("nothing queued")
	}
	if j.OwnerID != 7 || j.OwnerUID != "u-anna" || j.OwnerName != "Anna" || j.Lang != "ru" {
		t.Errorf("owner %d %q %q %q", j.OwnerID, j.OwnerUID, j.OwnerName, j.Lang)
	}
	if j.Title != "Title "+id1 || j.Channel != "Channel" || j.DurationSec != 212 || j.Height != 720 ||
		j.Size != 240<<20 || j.Transcode || j.Image != "aaaaaaaaaaa-maxresdefault.jpg" {
		t.Errorf("job %+v", j)
	}

	// a quality the video has not: the best below it, and the job says which
	got = decode[downloadAnswer](t, e.post(bob, "/api/download", `{"ref":"q:`+id2+`:2160"}`))
	if got.Message != "Added to the queue" || got.Job == nil || got.Job.Height != 1080 {
		t.Errorf("answer %+v, job %+v", got, got.Job)
	}
	if j, _ := e.q.Get(id2); j.Height != 1080 || j.Lang != "en" || j.OwnerUID != "u-bob" {
		t.Errorf("job %+v", j)
	}

	// a profile without a language: the server's, also in the job
	silent := anna
	silent.Lang = ""
	decode[downloadAnswer](t, e.post(silent, "/api/download", `{"ref":"q:`+id3+`:144"}`))
	if j, _ := e.q.Get(id3); j.Lang != "en" || j.Height != 720 {
		t.Errorf("job %+v", j)
	}
}

func TestDownloadBadRef(t *testing.T) {
	e := newEnv(t)
	bodies := []string{"", "{", `[]`, `{}`, `{"ref":1}`}
	for _, ref := range []string{
		"", "q:../../x:1080", "q:" + id1 + ":999", "v:" + id1, id1, "q:" + id1, "q:" + id1 + ":",
		"q:" + id1 + ":01080", "q:" + id1 + ":+1080", "q:" + id1 + ":1080:x", "q:" + id1 + ":4320", "x:" + id1 + ":1080",
		"q:--exec=true:1080", "q:" + id1 + "a:1080",
	} {
		b, _ := json.Marshal(map[string]string{"ref": ref})
		bodies = append(bodies, string(b))
	}
	bodies = append(bodies, `{"ref":"q:`+id1+`:1080","pad":"`+strings.Repeat("a", maxBody)+`"}`)
	for _, body := range bodies {
		w := e.post(anna, "/api/download", body)
		if w.Code != 400 || strings.TrimSpace(w.Body.String()) != `{"error":"Неверный запрос"}` {
			t.Errorf("%.80s: %d %s", body, w.Code, w.Body)
		}
	}
	if jobs := e.q.List(); len(jobs) > 0 || len(e.videos.asked()) > 0 {
		t.Errorf("queued %v, asked about %v", jobs, e.videos.asked())
	}
}

func TestDownloadTwice(t *testing.T) {
	e := newEnv(t)
	body := `{"ref":"q:` + id1 + `:1080"}`
	decode[downloadAnswer](t, e.post(anna, "/api/download", body))
	got := decode[downloadAnswer](t, e.post(bob, "/api/download", body))
	if got.Message != "Already in the queue" || got.Job == nil || got.Job.ID != id1 || got.Job.CanCancel {
		t.Errorf("answer %+v, job %+v", got, got.Job)
	}
	if asked := e.videos.asked(); !slices.Equal(asked, []string{id1}) {
		t.Errorf("asked about %v", asked)
	}
	if j, _ := e.q.Get(id1); len(e.q.List()) != 1 || j.OwnerUID != "u-anna" {
		t.Errorf("jobs %+v", e.q.List())
	}
}

func TestDownloadInLibrary(t *testing.T) {
	e := newEnv(t)
	e.core.have(id1, 42, "There")
	wantBody(t, e.post(anna, "/api/download", `{"ref":"q:`+id1+`:1080"}`), 200,
		`{"libraryItemId":42,"message":"Уже в медиатеке"}`)
	if len(e.q.List()) > 0 || len(e.videos.asked()) > 0 {
		t.Errorf("queued %v, asked about %v", e.q.List(), e.videos.asked())
	}
}

func TestDownloadError(t *testing.T) {
	e := newEnv(t)
	e.videos.fail(downloader.CodeSignIn)
	body := `{"ref":"q:` + id1 + `:1080"}`
	wantBody(t, e.post(bob, "/api/download", body), 422,
		`{"code":"sign_in","error":"This video needs a sign-in or an age check"}`)
	e.videos.answer(func(id string) (*video.Info, error) { return &video.Info{ID: id}, nil })
	wantBody(t, e.post(bob, "/api/download", body), 502, `{"code":"format","error":"No suitable formats"}`)
	e.core.failRefs(errCore)
	wantBody(t, e.post(bob, "/api/download", body), 502,
		`{"error":"Could not download the video. The addon's log has the details"}`)
	if jobs := e.q.List(); len(jobs) > 0 {
		t.Errorf("queued %v", jobs)
	}
}

func TestJobsVisibility(t *testing.T) {
	older := job(id2, bob, queue.StateDone)
	older.CreatedAt = older.CreatedAt.Add(-1)
	e := newEnv(t, older, job(id1, anna, queue.StateQueued), job(id3, bob, queue.StateImporting))

	got := decode[jobsAnswer](t, e.get(anna, "/api/jobs"))
	if len(got.Jobs) != 1 || got.Jobs[0].ID != id1 || got.Active != 1 || got.Jobs[0].Owner != "" {
		t.Errorf("anna sees %+v", got)
	}
	w := e.get(bob, "/api/jobs")
	got = decode[jobsAnswer](t, w)
	if len(got.Jobs) != 2 || got.Active != 1 || strings.Contains(w.Body.String(), `"owner"`) {
		t.Errorf("bob sees %s", w.Body)
	}
	got = decode[jobsAnswer](t, e.get(admin, "/api/jobs"))
	owners := map[string]string{}
	for _, j := range got.Jobs {
		owners[j.ID] = j.Owner
	}
	if len(got.Jobs) != 3 || got.Active != 2 || owners[id1] != "Anna" || owners[id2] != "Bob" || owners[id3] != "Bob" ||
		got.Jobs[2].ID != id2 {
		t.Errorf("the admin sees %+v", got)
	}
	wantBody(t, e.get(addonkit.User{ID: 11, UID: "u-new", Lang: "ru"}, "/api/jobs"), 200, `{"jobs":[],"active":0}`)
	// a profile without a key owns nothing
	wantBody(t, e.get(addonkit.User{ID: 12, Lang: "ru"}, "/api/jobs"), 200, `{"jobs":[],"active":0}`)
}

func TestJobFlags(t *testing.T) {
	type flags struct{ cancel, retry, remove bool }
	for state, want := range map[queue.State]flags{
		queue.StateQueued:      {cancel: true},
		queue.StateDownloading: {cancel: true},
		queue.StateProcessing:  {cancel: true},
		queue.StateImporting:   {},
		queue.StateDone:        {remove: true},
		queue.StateError:       {retry: true, remove: true},
	} {
		j := job(id1, anna, state)
		s := &server{}
		for _, u := range []addonkit.User{anna, admin} {
			v := s.jobView(caller{user: u, lang: "ru"}, j)
			if got := (flags{v.CanCancel, v.CanRetry, v.CanRemove}); got != want {
				t.Errorf("%s, %s: %+v, want %+v", state, u.Name, got, want)
			}
		}
		v := s.jobView(caller{user: bob, lang: "en"}, j)
		if v.CanCancel || v.CanRetry || v.CanRemove || v.Owner != "" {
			t.Errorf("%s: someone else may change it: %+v", state, v)
		}
	}
}

func TestJobTexts(t *testing.T) {
	for _, c := range []struct {
		state    queue.State
		fraction float64
		want     float64
		text     string
		problem  string
	}{
		{queue.StateQueued, 0, 0, "Queued", ""},
		{queue.StateDownloading, 0.29, 0.29, "Downloaded 29%", ""},
		{queue.StateDownloading, 0.4299, 0.4299, "Downloaded 42%", ""},
		{queue.StateProcessing, 0.99, 1, "Putting the file together", ""},
		{queue.StateImporting, 0, 1, "Adding to the library", ""},
		{queue.StateDone, 1, 1, "Done", ""},
		{queue.StateError, 0.5, 0.5, "", "The download stopped: no progress for 5 minutes"},
	} {
		j := job(id1, bob, c.state)
		j.Fraction = c.fraction
		v := (&server{}).jobView(caller{user: bob, lang: "en"}, j)
		if v.Fraction != c.want || v.Text != c.text || v.Error != c.problem {
			t.Errorf("%s: fraction %v, text %q, error %q", c.state, v.Fraction, v.Text, v.Error)
		}
		if (v.ErrorCode == downloader.CodeStalled) != (c.state == queue.StateError) {
			t.Errorf("%s: code %q", c.state, v.ErrorCode)
		}
		if (v.LibraryItemID == 42) != (c.state == queue.StateDone) {
			t.Errorf("%s: item %d", c.state, v.LibraryItemID)
		}
	}
}

func TestJobByID(t *testing.T) {
	e := newEnv(t, job(id1, anna, queue.StateQueued), job(id2, anna, queue.StateError))
	type answer struct {
		Job           *jobView `json:"job"`
		LibraryItemID int64    `json:"libraryItemId"`
	}
	// what someone else queued shows its progress
	got := decode[answer](t, e.get(bob, "/api/jobs/"+id1))
	if got.Job == nil || got.Job.State != queue.StateQueued || got.Job.CanCancel || got.Job.Owner != "" || got.LibraryItemID != 0 {
		t.Errorf("answer %+v, job %+v", got, got.Job)
	}
	wantBody(t, e.get(bob, "/api/jobs/"+id3), 200, `{"job":null}`)
	e.core.have(id3, 43, "t")
	wantBody(t, e.get(bob, "/api/jobs/"+id3), 200, `{"job":null,"libraryItemId":43}`)

	// the server does not answer: the job is told as it is, nothing is not
	e.core.failRefs(errCore)
	got = decode[answer](t, e.get(anna, "/api/jobs/"+id2))
	if got.Job == nil || got.Job.State != queue.StateError {
		t.Errorf("answer %+v", got)
	}
	wantBody(t, e.get(bob, "/api/jobs/"+id3), 502, `{"error":"Could not download the video. The addon's log has the details"}`)

	wantBody(t, e.get(bob, "/api/jobs/nothing"), 400, `{"error":"Bad request"}`)
}

func TestJobByIDDone(t *testing.T) {
	e := newEnv(t, job(id1, anna, queue.StateDone))
	e.core.have(id1, 42, "t")
	if w := e.get(anna, "/api/jobs/"+id1); w.Code != 200 || !strings.HasSuffix(strings.TrimSpace(w.Body.String()), `},"libraryItemId":42}`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	// the library has it no more: the done job goes
	delete(e.core.refs, queue.Ref(id1))
	wantBody(t, e.get(anna, "/api/jobs/"+id1), 200, `{"job":null}`)
}

func TestDelete(t *testing.T) {
	e := newEnv(t, job(id1, anna, queue.StateQueued), job(id2, anna, queue.StateDone), job(id3, anna, queue.StateImporting))
	wantBody(t, e.send(&anna, "DELETE", "/api/jobs/"+id1, ""), 200, `{"done":"Загрузка отменена"}`)
	wantBody(t, e.send(&admin, "DELETE", "/api/jobs/"+id2, ""), 200, `{"done":"Убрано из списка"}`)
	wantBody(t, e.send(&anna, "DELETE", "/api/jobs/"+id3, ""), 409,
		`{"error":"Видео уже добавляется в медиатеку"}`)
	wantBody(t, e.send(&anna, "DELETE", "/api/jobs/"+id1, ""), 404, `{"error":"Не найдено"}`)
	wantBody(t, e.send(&anna, "DELETE", "/api/jobs/nothing", ""), 400, `{"error":"Неверный запрос"}`)
	if jobs := e.q.List(); len(jobs) != 1 || jobs[0].VideoID != id3 {
		t.Errorf("jobs %+v", jobs)
	}
}

func TestDeleteForbidden(t *testing.T) {
	e := newEnv(t, job(id1, anna, queue.StateQueued))
	wantBody(t, e.send(&bob, "DELETE", "/api/jobs/"+id1, ""), 403,
		`{"error":"Only whoever started it or an administrator can do this"}`)
	if _, ok := e.q.Get(id1); !ok {
		t.Error("the job is gone")
	}
}

func TestRetry(t *testing.T) {
	e := newEnv(t, job(id1, anna, queue.StateError), job(id2, anna, queue.StateDone))
	retry := "/api/jobs/" + id1 + "/retry"
	wantBody(t, e.post(bob, retry, `{}`), 403, `{"error":"Only whoever started it or an administrator can do this"}`)
	wantBody(t, e.post(anna, retry, `{`), 400, `{"error":"Неверный запрос"}`)
	wantBody(t, e.post(anna, "/api/jobs/nothing/retry", `{}`), 400, `{"error":"Неверный запрос"}`)
	wantBody(t, e.post(anna, "/api/jobs/"+id3+"/retry", `{}`), 404, `{"error":"Не найдено"}`)
	wantBody(t, e.post(anna, "/api/jobs/"+id2+"/retry", `{}`), 409, `{"error":"Видео уже добавляется в медиатеку"}`)
	got := decode[downloadAnswer](t, e.post(anna, retry, `{}`))
	if got.Job == nil || got.Job.State != queue.StateQueued || got.Job.Error != "" || !got.Job.CanCancel {
		t.Errorf("job %+v", got.Job)
	}
	// a request without a body is fine too
	e = newEnv(t, job(id1, anna, queue.StateError))
	decode[downloadAnswer](t, e.post(admin, retry, ""))
}
