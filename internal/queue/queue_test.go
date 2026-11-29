package queue

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/library"
	"github.com/antresol-app/antresol/addonkit"
)

func fails(context.Context, int, downloader.DownloadRequest, func(downloader.Progress)) error {
	return &downloader.Error{Code: downloader.CodeUnavailable}
}

func TestAdd(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	given := request(id1)
	// what only the queue says
	given.State, given.ErrorCode, given.Done, given.Fraction = StateDone, downloader.CodeOther, 5, 0.5
	given.Root, given.Folder, given.LibraryItemID = "/elsewhere", "f", 3
	given.Selector, given.Fetched = "best", true
	j, added, err := q.Add(given)
	if err != nil || !added {
		t.Fatalf("Add: %v, %v", added, err)
	}
	want := request(id1)
	want.State, want.CreatedAt, want.UpdatedAt = StateQueued, e.clock.Now(), e.clock.Now()
	if j != want {
		t.Errorf("job %+v\nwant %+v", j, want)
	}
	if saved, ok := e.saved(id1); !ok || saved.State != StateQueued || saved.OwnerUID != "u7" {
		t.Errorf("saved %+v", saved)
	}
}

func TestAddWantsAnID(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	for _, id := range []string{"", "..", "short", "../../../etc", "aaaaaaaaaaaa"} {
		if _, added, err := q.Add(request(id)); err == nil || added {
			t.Errorf("Add(%q): %v, %v", id, added, err)
		}
	}
	if len(q.List()) != 0 {
		t.Errorf("jobs %+v", q.List())
	}
}

func TestAddNotSaved(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	if err := os.RemoveAll(e.dir); err != nil {
		t.Fatal(err)
	}
	if _, added, err := q.Add(request(id1)); err == nil || added {
		t.Errorf("Add: %v, %v", added, err)
	}
	if len(q.List()) != 0 {
		t.Errorf("jobs %+v", q.List())
	}
}

func TestAddDuplicate(t *testing.T) {
	e := newEnv(t)
	e.tool.download = fails
	q := e.open()
	first := e.add(q, id1)
	other := request(id1)
	other.Height, other.OwnerUID, other.OwnerID = 720, "u8", 8
	again := func() (Job, bool) {
		t.Helper()
		e.clock.advance(time.Second)
		j, added, err := q.Add(other)
		if err != nil {
			t.Fatal(err)
		}
		return j, added
	}
	if j, added := again(); added || j != first {
		t.Errorf("queued: %v, %+v", added, j)
	}
	stop := e.run(q)
	await(t, q, id1, StateError)
	stop()
	if j, added := again(); !added || j.State != StateQueued || j.ErrorCode != "" || j.OwnerUID != "u8" || j.Height != 720 {
		t.Errorf("after an error: %v, %+v", added, j)
	}
	e.tool.download = nil
	e.run(q)
	await(t, q, id1, StateDone)
	e.core.setRef(Ref(id1), 0)
	other.OwnerUID = "u9"
	if j, added := again(); !added || j.OwnerUID != "u9" || j.LibraryItemID != 0 {
		t.Errorf("after done: %v, %+v", added, j)
	}
	if len(q.List()) != 1 {
		t.Errorf("jobs %+v", q.List())
	}
}

func TestRetryPermissions(t *testing.T) {
	e := newEnv(t)
	e.tool.download = fails
	q := e.open()
	e.add(q, id1)
	stop := e.run(q)
	await(t, q, id1, StateError)
	stop()
	e.add(q, id2)
	for _, a := range []Actor{{UID: "u8"}, {}} {
		if _, err := q.Retry(id1, a); !errors.Is(err, ErrForbidden) {
			t.Errorf("Retry by %+v: %v", a, err)
		}
	}
	if stateOf(q, id1) != StateError {
		t.Errorf("state %s", stateOf(q, id1))
	}
	if _, err := q.Retry(id3, Actor{IsAdmin: true}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Retry of nothing: %v", err)
	}
	if _, err := q.Retry(id2, Actor{IsAdmin: true}); !errors.Is(err, ErrBusy) {
		t.Errorf("Retry of a queued job: %v", err)
	}
	e.clock.advance(time.Second)
	if _, err := q.Retry(id1, Actor{UID: "u7"}); err != nil {
		t.Errorf("Retry by the owner: %v", err)
	}
	// to the end of the queue
	if list := q.List(); list[0].VideoID != id1 || !list[0].CreatedAt.Equal(e.clock.Now()) {
		t.Errorf("List %+v", list)
	}
	var order []string
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		order = append(order, r.ID)
		return &downloader.Error{Code: downloader.CodeUnavailable}
	}
	stop = e.run(q)
	await(t, q, id1, StateError)
	stop()
	if fmt.Sprint(order) != fmt.Sprint([]string{id2, id1}) {
		t.Errorf("order %q", order)
	}
	if _, err := q.Retry(id1, Actor{UID: "else", IsAdmin: true}); err != nil {
		t.Errorf("Retry by an admin: %v", err)
	}
}

// A job without an owner's id is nobody's but the admins'.
func TestNoOwner(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	j := request(id1)
	j.OwnerUID = ""
	if _, _, err := q.Add(j); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Cancel(id1, Actor{}); !errors.Is(err, ErrForbidden) {
		t.Errorf("Cancel: %v", err)
	}
}

func TestCancelQueued(t *testing.T) {
	e := newEnv(t)
	e.store(Job{VideoID: id1, OwnerUID: "u7", Height: 1080, State: StateQueued, Root: e.root})
	put(t, filepath.Join(e.work(id1), "video.mp4.part"), "part")
	q := e.open()
	j, err := q.Cancel(id1, Actor{UID: "u7"})
	if err != nil || j.VideoID != id1 {
		t.Fatalf("Cancel: %+v, %v", j, err)
	}
	if _, ok := q.Get(id1); ok {
		t.Error("the job is there")
	}
	if _, ok := e.saved(id1); ok {
		t.Error("the job is saved")
	}
	wantGone(t, e.work(id1))
	if _, err := q.Cancel(id1, Actor{UID: "u7"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("again: %v", err)
	}
	e.add(q, id2)
	e.run(q)
	await(t, q, id2, StateDone)
	if n := len(e.tool.requests()); n != 1 {
		t.Errorf("%d downloads", n)
	}
}

func TestCancelRunningLeavesNothing(t *testing.T) {
	e := newEnv(t)
	ended := false
	wait := untilStopped(t, &ended)
	e.tool.download = func(ctx context.Context, n int, r downloader.DownloadRequest, on func(downloader.Progress)) error {
		if r.ID == id1 {
			return wait(ctx, n, r, on)
		}
		return writeVideo(r)
	}
	q := e.open()
	e.add(q, id1)
	e.add(q, id2)
	e.run(q)
	downloading(t, e, id1)
	j, err := q.Cancel(id1, Actor{UID: "u7"})
	if err != nil || j.VideoID != id1 {
		t.Fatalf("Cancel: %+v, %v", j, err)
	}
	if !ended {
		t.Error("Cancel returned before the download ended")
	}
	wantGone(t, e.work(id1))
	if _, ok := q.Get(id1); ok {
		t.Error("the job is there")
	}
	if _, ok := e.saved(id1); ok {
		t.Error("the job is saved")
	}
	await(t, q, id2, StateDone)
	if got := folders(t, e.root); len(got) != 1 {
		t.Errorf("folders %q", got)
	}
}

func TestCancelForbidden(t *testing.T) {
	e := newEnv(t)
	e.tool.download = untilStopped(t, nil)
	q := e.open()
	e.add(q, id1)
	e.run(q)
	downloading(t, e, id1)
	for _, a := range []Actor{{UID: "u8"}, {}} {
		if _, err := q.Cancel(id1, a); !errors.Is(err, ErrForbidden) {
			t.Errorf("Cancel by %+v: %v", a, err)
		}
	}
	if stateOf(q, id1) != StateDownloading {
		t.Errorf("state %s", stateOf(q, id1))
	}
	if _, err := q.Cancel(id1, Actor{UID: "u8", IsAdmin: true}); err != nil {
		t.Errorf("Cancel by an admin: %v", err)
	}
}

func TestCancelImportingBusy(t *testing.T) {
	e := newEnv(t)
	release := make(chan struct{})
	e.core.importFn = func(_ context.Context, _ int, c importCall) (addonkit.ImportResult, error) {
		<-release
		return e.core.imported(c, 5), nil
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	eventually(t, "an import", func() bool { return len(e.core.calls()) == 1 })
	if _, err := q.Cancel(id1, Actor{UID: "u7"}); !errors.Is(err, ErrBusy) {
		t.Errorf("Cancel: %v", err)
	}
	close(release)
	await(t, q, id1, StateDone)
}

func TestCancelDuringProcessingNeverPublishes(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	var running context.Context
	e.tool.download = func(ctx context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		running = ctx
		return writeVideo(r)
	}
	cancelled := make(chan error, 1)
	e.tool.ffmpeg = func() {
		go func() {
			_, err := q.Cancel(id1, Actor{UID: "u7"})
			cancelled <- err
		}()
		<-running.Done()
	}
	e.add(q, id1)
	e.run(q)
	if err := <-cancelled; err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, ok := q.Get(id1); ok {
		t.Error("the job is there")
	}
	if got := folders(t, e.root); len(got) != 0 || len(e.core.calls()) != 0 {
		t.Errorf("published %q, imports %v", got, e.core.calls())
	}
	wantGone(t, e.work(id1))
}

// A cancel that comes after the folder was put together, just before the move.
func TestCommitAfterCancelNeverPublishes(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	e.add(q, id1)
	r := q.next(context.Background())
	if r == nil {
		t.Fatal("no job")
	}
	cancelled := make(chan error, 1)
	go func() {
		_, err := q.Cancel(id1, Actor{UID: "u7"})
		cancelled <- err
	}()
	<-r.ctx.Done()
	if err := q.commit(r, "folder"); err == nil {
		t.Error("committed")
	}
	if stateOf(q, id1) == StateImporting {
		t.Error("importing")
	}
	q.finish(r, context.Canceled)
	if err := <-cancelled; err != nil {
		t.Errorf("Cancel: %v", err)
	}
}

func TestCancelDoneRemovesFromListOnly(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)
	if _, err := q.Cancel(id1, Actor{UID: "u8"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("Cancel by a stranger: %v", err)
	}
	if _, err := q.Cancel(id1, Actor{UID: "u7"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.Get(id1); ok {
		t.Error("the job is there")
	}
	wantThere(t, e.published(id1))
}

func TestCancelError(t *testing.T) {
	e := newEnv(t)
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		put(t, filepath.Join(r.Dir, "video.mp4.part"), "part")
		return &downloader.Error{Code: downloader.CodeStalled}
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateError)
	wantThere(t, e.work(id1))
	if _, err := q.Cancel(id1, Actor{UID: "u7"}); err != nil {
		t.Fatal(err)
	}
	wantGone(t, e.work(id1))
	if len(q.List()) != 0 {
		t.Errorf("jobs %+v", q.List())
	}
}

// A job that has ended stays, with what its work folder holds, whoever asks.
func TestCancelActiveLeavesEndedJobs(t *testing.T) {
	e := newEnv(t)
	e.store(Job{VideoID: id1, OwnerUID: "u7", State: StateError, ErrorCode: downloader.CodeStalled, Root: e.root,
		UpdatedAt: e.clock.Now()},
		Job{VideoID: id2, OwnerUID: "u7", State: StateDone, LibraryItemID: 4})
	put(t, filepath.Join(e.work(id1), "video.mp4.part"), "part")
	q := e.open()
	for _, id := range []string{id1, id2} {
		for _, a := range []Actor{{UID: "u7"}, {UID: "u8"}, {IsAdmin: true}} {
			if _, err := q.CancelActive(id, a); !errors.Is(err, ErrEnded) {
				t.Errorf("CancelActive(%s) by %+v: %v", id, a, err)
			}
		}
		if _, ok := q.Get(id); !ok {
			t.Errorf("job %s is gone", id)
		}
	}
	wantContent(t, filepath.Join(e.work(id1), "video.mp4.part"), "part")
	if _, err := q.CancelActive(id3, Actor{IsAdmin: true}); !errors.Is(err, ErrNotFound) {
		t.Errorf("no job: %v", err)
	}
}

func TestCancelActive(t *testing.T) {
	e := newEnv(t)
	e.tool.download = untilStopped(t, nil)
	q := e.open()
	e.add(q, id1)
	e.add(q, id2)
	e.run(q)
	downloading(t, e, id1)
	for _, id := range []string{id1, id2} { // the running one and the queued one
		if _, err := q.CancelActive(id, Actor{UID: "u8"}); !errors.Is(err, ErrForbidden) {
			t.Errorf("CancelActive(%s) by a stranger: %v", id, err)
		}
	}
	for _, id := range []string{id2, id1} {
		if was, err := q.CancelActive(id, Actor{UID: "u7"}); err != nil || was.VideoID != id {
			t.Errorf("CancelActive(%s): %+v, %v", id, was, err)
		}
	}
	if list := q.List(); len(list) != 0 {
		t.Errorf("jobs %+v", list)
	}
	wantGone(t, e.work(id1))
}

func TestOldErrorDirsRemoved(t *testing.T) {
	e := newEnv(t)
	e.store(Job{VideoID: id1, State: StateError, ErrorCode: downloader.CodeStalled, Root: e.root, UpdatedAt: e.clock.Now()},
		Job{VideoID: id2, State: StateQueued, Root: e.root, UpdatedAt: e.clock.Now()})
	for _, id := range []string{id1, id2} {
		put(t, filepath.Join(e.work(id), "video.mp4.part"), "part")
	}
	e.clock.advance(7 * 24 * time.Hour)
	e.open()
	wantThere(t, e.work(id1))
	e.clock.advance(time.Second)
	q := e.open()
	wantGone(t, e.work(id1))
	wantThere(t, e.work(id2))
	if stateOf(q, id1) != StateError {
		t.Errorf("state %s", stateOf(q, id1))
	}
}

// While the addon runs a failed job's work goes after the same seven days, by
// itself.
func TestOldErrorDirsRemovedWhileRunning(t *testing.T) {
	e := newEnv(t)
	e.deps.Sweep = 5 * time.Millisecond
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		put(t, filepath.Join(r.Dir, "video.mp4.part"), "part")
		return &downloader.Error{Code: downloader.CodeStalled}
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateError)
	e.clock.advance(7 * 24 * time.Hour)
	time.Sleep(50 * time.Millisecond)
	wantThere(t, e.work(id1))
	e.clock.advance(time.Second)
	eventually(t, "the sweep", func() bool {
		_, err := os.Lstat(e.work(id1))
		return errors.Is(err, fs.ErrNotExist)
	})
	if j, ok := q.Get(id1); !ok || j.State != StateError || j.ErrorCode != downloader.CodeStalled {
		t.Errorf("job %+v", j)
	}
}

// The sweep is not made under a running download: it comes after it.
func TestNoSweepDuringDownload(t *testing.T) {
	e := newEnv(t)
	e.deps.Sweep = time.Millisecond
	release := make(chan struct{})
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		put(t, filepath.Join(r.Dir, "video.mp4.part"), "part")
		if r.ID == id1 {
			return &downloader.Error{Code: downloader.CodeStalled}
		}
		<-release
		return writeVideo(r)
	}
	q := e.open()
	e.add(q, id1)
	e.add(q, id2)
	e.run(q)
	await(t, q, id1, StateError)
	downloaded := filepath.Join(e.work(id2), "video.mp4.part")
	eventually(t, "the second download", func() bool {
		_, err := os.Lstat(downloaded)
		return err == nil
	})
	e.clock.advance(8 * 24 * time.Hour)
	time.Sleep(50 * time.Millisecond)
	wantThere(t, e.work(id1))
	close(release)
	await(t, q, id2, StateDone)
	eventually(t, "the sweep", func() bool {
		_, err := os.Lstat(e.work(id1))
		return errors.Is(err, fs.ErrNotExist)
	})
}

func TestInLibraryDropsStaleDone(t *testing.T) {
	e := newEnv(t)
	e.store(Job{VideoID: id1, State: StateDone, LibraryItemID: 4},
		Job{VideoID: id2, State: StateQueued},
		Job{VideoID: id3, State: StateError})
	e.core.setRef(Ref(id1), 9)
	q := e.open()
	ctx := context.Background()
	if item, ok, err := q.InLibrary(ctx, id1); err != nil || !ok || item != 9 {
		t.Errorf("InLibrary = %d, %v, %v", item, ok, err)
	}
	e.core.refsErr = errors.New("no answer")
	if _, ok, err := q.InLibrary(ctx, id1); err == nil || ok {
		t.Errorf("InLibrary = %v, %v", ok, err)
	}
	if stateOf(q, id1) != StateDone {
		t.Error("the job was dropped")
	}
	e.core.refsErr = nil
	e.core.setRef(Ref(id1), 0)
	for _, id := range []string{id1, id2, id3, "ddddddddddd", ".."} {
		if _, ok, err := q.InLibrary(ctx, id); err != nil || ok {
			t.Errorf("InLibrary(%s) = %v, %v", id, ok, err)
		}
	}
	if _, ok := q.Get(id1); ok {
		t.Error("the done job is there")
	}
	if _, ok := e.saved(id1); ok {
		t.Error("the done job is saved")
	}
	if len(q.List()) != 2 {
		t.Errorf("jobs %+v", q.List())
	}
}

// A job that finishes while the question is being answered stays: the answer is
// from before.
func TestInLibraryKeepsJustFinished(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	e.add(q, id1)
	stop := func() {}
	e.core.onRefs = func() {
		e.core.mu.Lock()
		e.core.onRefs = nil // the worker asks too
		e.core.mu.Unlock()
		stop = e.run(q)
		await(t, q, id1, StateDone)
	}
	if _, ok, err := q.InLibrary(context.Background(), id1); ok || err != nil {
		t.Errorf("InLibrary = %v, %v", ok, err)
	}
	stop()
	if stateOf(q, id1) != StateDone {
		t.Error("the job was dropped")
	}
}

func TestHistoryLimit(t *testing.T) {
	e := newEnv(t)
	var jobs []Job
	for i := range 50 {
		jobs = append(jobs, Job{VideoID: fmt.Sprintf("done%07d", i), State: StateDone,
			UpdatedAt: e.clock.Now().Add(time.Duration(i-100) * time.Minute)})
	}
	jobs = append(jobs, Job{VideoID: id2, State: StateError, UpdatedAt: e.clock.Now().Add(-200 * time.Minute)})
	e.store(jobs...)
	e.core.setRef(Ref(id1), 3)
	q := e.open()
	if n := len(q.List()); n != 51 {
		t.Fatalf("%d jobs", n)
	}
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)
	done := 0
	for _, j := range q.List() {
		if j.State == StateDone {
			done++
		}
	}
	if done != 50 || len(q.List()) != 51 {
		t.Errorf("%d done of %d", done, len(q.List()))
	}
	if _, ok := q.Get("done0000000"); ok {
		t.Error("the oldest done job is there")
	}
	if _, ok := q.Get("done0000001"); !ok {
		t.Error("the next one is gone")
	}
}

func TestCorruptQueueFile(t *testing.T) {
	for name, content := range map[string]string{
		"garbage": "{\"version\":1,\"jobs\":[", "another version": `{"version":2,"jobs":[]}`, "empty": "",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			put(t, filepath.Join(e.dir, "queue.json"), content)
			q := e.open()
			if len(q.List()) != 0 {
				t.Errorf("jobs %+v", q.List())
			}
			wantContent(t, filepath.Join(e.dir, "queue.json.bad"), content)
			wantGone(t, filepath.Join(e.dir, "queue.json"))
			e.add(q, id1)
		})
	}
}

// A queue that cannot be read is not an empty one: its work folders would go.
func TestOpenUnreadable(t *testing.T) {
	e := newEnv(t)
	if err := os.Mkdir(filepath.Join(e.dir, "queue.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(e.dir, e.deps); err == nil {
		t.Error("no error")
	}
}

func TestOpenMakesItsFolder(t *testing.T) {
	e := newEnv(t)
	e.dir = filepath.Join(e.dir, "data", "queue")
	q := e.open()
	e.add(q, id1)
}

// What the file says reaches no path unchecked.
func TestStoredJobsAreChecked(t *testing.T) {
	e := newEnv(t)
	e.store(
		Job{VideoID: "", State: StateError, Root: e.root},
		Job{VideoID: "..", State: StateError, Root: e.root},
		Job{VideoID: "../..", State: StateQueued, Root: e.root},
		Job{VideoID: id2, State: "what", Root: e.root},
		Job{VideoID: id1, State: StateQueued, Height: 1080},
		Job{VideoID: id1, State: StateDone},
		// a root that is not absolute is no root
		Job{VideoID: id3, State: StateError, OwnerUID: "u7", Root: "."},
	)
	put(t, filepath.Join(e.root, "Weblink", "film", "film.mp4"), "x")
	put(t, filepath.Join(e.work(id2), "video.mp4.part"), "x")
	e.clock.advance(30 * 24 * time.Hour)
	q := e.open()
	list := q.List()
	if len(list) != 2 || stateOf(q, id1) != StateQueued || stateOf(q, id3) != StateError {
		t.Errorf("jobs %+v", list)
	}
	wantThere(t, filepath.Join(e.root, "Weblink", "film", "film.mp4"))
	wantThere(t, e.work(id2))
	t.Chdir(t.TempDir())
	relative := library.WorkDir(".", id3)
	put(t, filepath.Join(relative, "f"), "x")
	if _, err := q.Cancel(id3, Actor{UID: "u7"}); err != nil {
		t.Fatal(err)
	}
	wantThere(t, relative)
}
