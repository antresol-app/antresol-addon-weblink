package queue

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/library"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

func TestDownloadToDone(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	var seen []State
	note := func() { seen = append(seen, stateOf(q, id1)) }
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		note()
		if r.ID != id1 || r.Selector != selector(t, 1080) || r.Dir != e.work(id1) {
			t.Errorf("request %+v", r)
		}
		return writeVideo(r)
	}
	e.tool.ffmpeg = note
	e.core.importFn = func(_ context.Context, _ int, c importCall) (addonkit.ImportResult, error) {
		note()
		return e.core.imported(c, 100), nil
	}
	e.add(q, id1)
	note()
	e.run(q)
	j := await(t, q, id1, StateDone)
	note()

	want := []State{StateQueued, StateDownloading, StateProcessing, StateImporting, StateDone}
	if !slices.Equal(seen, want) {
		t.Errorf("states %q", seen)
	}
	path := e.published(id1)
	wantContent(t, path, "video "+selector(t, 1080))
	wantThere(t, strings.TrimSuffix(path, ".mp4")+".nfo")
	wantGone(t, e.work(id1))
	calls := e.core.calls()
	if len(calls) != 1 || !slices.Equal(calls[0].paths, []string{path}) || calls[0].ref != "link:"+id1 || calls[0].owner != 7 {
		t.Errorf("imports %+v", calls)
	}
	if j.LibraryItemID != 100 || j.ErrorCode != "" || j.Fraction != 1 {
		t.Errorf("job %+v", j)
	}
	if j.Title != "Title "+id1 || j.Channel != "Channel" || j.DurationSec != 100 || j.Image != "img" ||
		j.Height != 1080 || j.Transcode || j.Size != videoBytes+audioBytes {
		t.Errorf("job %+v", j)
	}
	if j.Root != e.root || j.Folder != filepath.Base(filepath.Dir(path)) {
		t.Errorf("root %q, folder %q", j.Root, j.Folder)
	}
	if saved, ok := e.saved(id1); !ok || saved.State != StateDone || saved.LibraryItemID != 100 {
		t.Errorf("saved %+v", saved)
	}
}

// The server's language names the genre, though the job's profile reads another.
func TestGenreOfTheServer(t *testing.T) {
	e := newEnv(t)
	e.deps.Locale = "en"
	q := e.open()
	j := request(id1)
	j.Lang = "ru"
	if _, _, err := q.Add(j); err != nil {
		t.Fatal(err)
	}
	e.run(q)
	await(t, q, id1, StateDone)
	nfo, err := os.ReadFile(strings.TrimSuffix(e.published(id1), ".mp4") + ".nfo")
	if err != nil || !strings.Contains(string(nfo), "<genre>From a link</genre>") ||
		!strings.Contains(string(nfo), "07.03.2024") {
		t.Errorf("the .nfo (%v):\n%s", err, nfo)
	}
}

func TestOneAtATime(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	var order []string
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		order = append(order, "start "+r.ID)
		time.Sleep(30 * time.Millisecond)
		order = append(order, "end "+r.ID)
		return writeVideo(r)
	}
	e.add(q, id2) // the older one, whatever its id
	e.add(q, id1)
	if n := q.Active(); n != 2 {
		t.Errorf("Active = %d", n)
	}
	if list := q.List(); len(list) != 2 || list[0].VideoID != id1 || list[1].VideoID != id2 {
		t.Errorf("List %+v", list)
	}
	stop := e.run(q)
	await(t, q, id1, StateDone)
	stop()
	want := []string{"start " + id2, "end " + id2, "start " + id1, "end " + id1}
	if !slices.Equal(order, want) {
		t.Errorf("order %q", order)
	}
	if n := q.Active(); n != 0 {
		t.Errorf("Active = %d", n)
	}
}

// A job added while the worker waits is taken at once.
func TestAddWhileRunning(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	e.run(q)
	e.add(q, id1)
	await(t, q, id1, StateDone)
	e.add(q, id2)
	await(t, q, id2, StateDone)
}

func TestAlreadyInLibrary(t *testing.T) {
	e := newEnv(t)
	e.core.setRef(Ref(id1), 55)
	put(t, filepath.Join(e.work(id1), "video.mp4.part"), "left")
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateDone); j.LibraryItemID != 55 {
		t.Errorf("item %d", j.LibraryItemID)
	}
	if len(e.tool.requests()) != 0 || len(e.core.calls()) != 0 {
		t.Errorf("downloads %v, imports %v", e.tool.requests(), e.core.calls())
	}
	wantGone(t, e.work(id1))
}

// The folder is there and the library has no reference: it is imported as it is.
func TestAdoptsExistingFolder(t *testing.T) {
	e := newEnv(t)
	name := library.Name("An older title", id1)
	path := filepath.Join(e.root, "Weblink", name, name+".mp4")
	put(t, path, "theirs")
	put(t, filepath.Join(e.work(id1), "video.mp4.part"), "left")
	q := e.open()
	e.add(q, id1)
	e.run(q)
	j := await(t, q, id1, StateDone)
	calls := e.core.calls()
	if len(calls) != 1 || !slices.Equal(calls[0].paths, []string{path}) || len(e.tool.requests()) != 0 {
		t.Errorf("imports %+v, downloads %v", calls, e.tool.requests())
	}
	if j.Folder != name {
		t.Errorf("folder %q", j.Folder)
	}
	wantContent(t, path, "theirs")
	wantGone(t, e.work(id1))
}

// A folder left behind without its video takes the new one.
func TestReusesLeftoverFolder(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Dir(e.published(id1))
	put(t, filepath.Join(dir, "poster.jpg"), "old")
	put(t, filepath.Join(dir, "note.txt"), "mine")
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)
	wantContent(t, e.published(id1), "video "+selector(t, 1080))
	wantContent(t, filepath.Join(dir, "note.txt"), "mine")
	if got := folders(t, e.root); len(got) != 1 {
		t.Errorf("folders %q", got)
	}
}

func TestNoMoviesFolder(t *testing.T) {
	away := filepath.Join(t.TempDir(), "disk", "movies")
	file := filepath.Join(t.TempDir(), "file")
	put(t, file, "x")
	for name, root := range map[string]string{
		"none": "", "missing": away, "a file": file, "below a file": filepath.Join(file, "movies"), "relative": "movies",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.core.setRoot(root)
			q := e.open()
			e.add(q, id1)
			e.run(q)
			if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeNoFolder {
				t.Errorf("code %q", j.ErrorCode)
			}
			if len(e.tool.requests()) != 0 {
				t.Error("downloaded")
			}
			wantGone(t, away)
			wantGone(t, "movies")
		})
	}
}

// The disk goes away between the look at it and the download.
func TestMoviesFolderGoneBeforeDownload(t *testing.T) {
	e := newEnv(t)
	root := filepath.Join(e.root, "movies")
	put(t, filepath.Join(root, film), "film")
	e.core.setRoot(root)
	e.videos.get = func(id string) (*video.Info, error) {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
		return info(id, 1080), nil
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateError)
	if len(e.tool.requests()) != 0 {
		t.Error("downloaded")
	}
	wantGone(t, root)
}

func TestMoviesFolderChanged(t *testing.T) {
	e := newEnv(t)
	e.tool.download = func(_ context.Context, n int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		if n == 1 {
			put(t, filepath.Join(r.Dir, "video.f1.mp4.part"), "part")
			return &downloader.Error{Code: downloader.CodeStalled}
		}
		wantGone(t, filepath.Join(r.Dir, "video.f1.mp4.part"))
		return writeVideo(r)
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateError)
	old := e.work(id1)
	wantThere(t, old)
	other := moviesDir(t)
	e.core.setRoot(other)
	if _, err := q.Retry(id1, Actor{IsAdmin: true}); err != nil {
		t.Fatal(err)
	}
	if j := await(t, q, id1, StateDone); j.Root != other {
		t.Errorf("root %q", j.Root)
	}
	wantGone(t, old)
}

func TestCoreUnreachable(t *testing.T) {
	e := newEnv(t)
	e.core.infoErr = errors.New("no answer")
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeOther {
		t.Errorf("code %q", j.ErrorCode)
	}
}

func TestLookupFails(t *testing.T) {
	e := newEnv(t)
	e.videos.get = func(string) (*video.Info, error) { return nil, &downloader.Error{Code: downloader.CodeBotCheck} }
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeBotCheck {
		t.Errorf("code %q", j.ErrorCode)
	}
}

func TestNoQualityOffered(t *testing.T) {
	e := newEnv(t)
	e.videos.offer()
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeFormat {
		t.Errorf("code %q", j.ErrorCode)
	}
}

func TestNoSpace(t *testing.T) {
	const have = 1000
	need := int64(2*(videoBytes+audioBytes) - have + 2<<30)
	for _, c := range []struct {
		name  string
		free  int64
		state State
	}{
		{"nothing", 1, StateError},
		{"a byte short", need - 1, StateError},
		{"just enough", need, StateDone},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.deps.Free = func(path string) (int64, error) {
				if path != e.root {
					t.Errorf("Free(%q)", path)
				}
				return c.free, nil
			}
			put(t, filepath.Join(e.work(id1), "video.f137.mp4.part"), strings.Repeat("x", have))
			// an unfinished video does not count: it goes before the download
			put(t, filepath.Join(e.work(id1), "video.mp4"), strings.Repeat("x", 500))
			// the work folder is that of a job of an earlier run
			e.store(Job{VideoID: id1, Height: 1080, State: StateQueued, Root: e.root, Selector: selector(t, 1080)})
			q := e.open()
			e.run(q)
			j := await(t, q, id1, c.state)
			if c.state == StateDone {
				return
			}
			if j.ErrorCode != downloader.CodeNoSpace || len(e.tool.requests()) != 0 {
				t.Errorf("code %q, downloads %d", j.ErrorCode, len(e.tool.requests()))
			}
			wantGone(t, e.work(id1))
		})
	}
}

func TestNoSpaceDuringDownload(t *testing.T) {
	for name, failure := range map[string]error{
		"said by the tool": &downloader.Error{Code: downloader.CodeNoSpace},
		"of the disk":      &os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
				put(t, filepath.Join(r.Dir, "video.f1.mp4.part"), "part")
				return failure
			}
			q := e.open()
			e.add(q, id1)
			e.run(q)
			if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeNoSpace {
				t.Errorf("code %q", j.ErrorCode)
			}
			wantGone(t, e.work(id1))
		})
	}
}

func TestErrorCodes(t *testing.T) {
	path := func(err error) error { return &os.LinkError{Op: "rename", Old: "a", New: "b", Err: err} }
	for _, c := range []struct {
		err  error
		want downloader.Code
	}{
		{&downloader.Error{Code: downloader.CodeSignIn}, downloader.CodeSignIn},
		{path(syscall.ENOSPC), downloader.CodeNoSpace},
		{path(syscall.EDQUOT), downloader.CodeNoSpace},
		{path(syscall.EACCES), downloader.CodeNoPermission},
		{path(syscall.EPERM), downloader.CodeNoPermission},
		{path(syscall.EROFS), downloader.CodeNoPermission},
		{fs.ErrPermission, downloader.CodeNoPermission},
		{path(syscall.EIO), downloader.CodeOther},
		{errors.New("what"), downloader.CodeOther},
	} {
		if got := codeOf(c.err); got != c.want {
			t.Errorf("codeOf(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestFormatVanished(t *testing.T) {
	e := newEnv(t)
	e.tool.download = func(_ context.Context, n int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		if n == 1 {
			e.videos.offer(720) // what a fresh question will tell
			return &downloader.Error{Code: downloader.CodeFormat}
		}
		if got := e.videos.forgotten(); !slices.Equal(got, []string{id1}) {
			t.Errorf("forgotten %q", got)
		}
		return writeVideo(r)
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)
	requests := e.tool.requests()
	if len(requests) != 2 || requests[1].Selector != selector(t, 720) {
		t.Errorf("requests %+v", requests)
	}
	wantContent(t, e.published(id1), "video "+selector(t, 720))
}

func TestFormatVanishedTwice(t *testing.T) {
	e := newEnv(t)
	e.tool.download = func(context.Context, int, downloader.DownloadRequest, func(downloader.Progress)) error {
		return &downloader.Error{Code: downloader.CodeFormat}
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeFormat {
		t.Errorf("code %q", j.ErrorCode)
	}
	if n := len(e.tool.requests()); n != 2 {
		t.Errorf("%d downloads", n)
	}
}

func TestErrorKeepsPartialForRetry(t *testing.T) {
	e := newEnv(t)
	e.tool.download = func(_ context.Context, n int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		part := filepath.Join(r.Dir, "video.f1.mp4.part")
		if n == 1 {
			put(t, part, "part")
			return &downloader.Error{Code: downloader.CodeStalled, Line: "no progress"}
		}
		wantContent(t, part, "part")
		return writeVideo(r)
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeStalled {
		t.Errorf("code %q", j.ErrorCode)
	}
	if saved, _ := e.saved(id1); saved.State != StateError || saved.ErrorCode != downloader.CodeStalled {
		t.Errorf("saved %+v", saved)
	}
	wantContent(t, filepath.Join(e.work(id1), "video.f1.mp4.part"), "part")
	j, err := q.Retry(id1, Actor{UID: "u7"})
	if err != nil || j.State != StateQueued || j.ErrorCode != "" {
		t.Fatalf("Retry: %+v, %v", j, err)
	}
	await(t, q, id1, StateDone)
}

// A video.mp4 nobody saw finished is not taken for the video.
func TestUnfinishedVideoIsDownloadedAgain(t *testing.T) {
	e := newEnv(t)
	put(t, filepath.Join(e.work(id1), "video.mp4"), "half")
	e.store(Job{VideoID: id1, Height: 1080, State: StateDownloading, Root: e.root, Selector: selector(t, 1080)})
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		wantGone(t, filepath.Join(r.Dir, "video.mp4")) // the tool would keep it
		return writeVideo(r)
	}
	q := e.open()
	e.run(q)
	await(t, q, id1, StateDone)
	if n := len(e.tool.requests()); n != 1 {
		t.Errorf("%d downloads", n)
	}
	wantContent(t, e.published(id1), "video "+selector(t, 1080))
}

// Partial files nobody knows the format of are not gone on with.
func TestUnknownPartialIsDropped(t *testing.T) {
	e := newEnv(t)
	part := filepath.Join(e.work(id1), "video.mp4.part")
	put(t, part, "of what?")
	e.store(Job{VideoID: id1, Height: 1080, State: StateQueued, Root: e.root})
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		wantGone(t, part)
		return writeVideo(r)
	}
	q := e.open()
	e.run(q)
	await(t, q, id1, StateDone)
}

// block makes publishing the video fail, until the returned call.
func block(t *testing.T, e *env, id string) (unblock func()) {
	t.Helper()
	path := e.published(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "away", "x"), path); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAddOtherQualityDropsOldFile(t *testing.T) {
	for name, finished := range map[string]bool{"a finished download": true, "an unfinished one": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			unblock := func() {}
			if finished {
				unblock = block(t, e, id1)
			} else {
				e.tool.download = func(_ context.Context, n int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
					if err := writeVideo(r); err != nil || n > 1 {
						return err
					}
					return &downloader.Error{Code: downloader.CodeStalled}
				}
			}
			q := e.open()
			e.add(q, id1)
			stop := e.run(q)
			await(t, q, id1, StateError)
			stop()
			wantThere(t, e.work(id1))
			unblock()

			again := request(id1)
			again.Height = 720
			if _, added, err := q.Add(again); err != nil || !added {
				t.Fatalf("Add: %v, %v", added, err)
			}
			wantGone(t, e.work(id1))
			e.run(q)
			await(t, q, id1, StateDone)
			wantContent(t, e.published(id1), "video "+selector(t, 720))
		})
	}
}

// The same quality again goes on from what is there.
func TestAddSameQualityKeepsFinishedFile(t *testing.T) {
	e := newEnv(t)
	unblock := block(t, e, id1)
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateError)
	unblock()
	e.add(q, id1)
	await(t, q, id1, StateDone)
	if n := len(e.tool.requests()); n != 1 {
		t.Errorf("%d downloads", n)
	}
	wantContent(t, e.published(id1), "video "+selector(t, 1080))
}

// A finished file of a quality that is not the one picked now is not published.
func TestRetryAfterQualityChanged(t *testing.T) {
	e := newEnv(t)
	unblock := block(t, e, id1)
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateError)
	unblock()
	e.videos.offer(720)
	if _, err := q.Retry(id1, Actor{UID: "u7"}); err != nil {
		t.Fatal(err)
	}
	await(t, q, id1, StateDone)
	if n := len(e.tool.requests()); n != 2 {
		t.Errorf("%d downloads", n)
	}
	wantContent(t, e.published(id1), "video "+selector(t, 720))
}

// A finished video needs no room for a download.
func TestFinishedVideoNeedsNoSpace(t *testing.T) {
	e := newEnv(t)
	unblock := block(t, e, id1)
	var free int64 = 1 << 50
	e.deps.Free = func(string) (int64, error) { return free, nil }
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateError)
	unblock()
	free = 1
	if _, err := q.Retry(id1, Actor{UID: "u7"}); err != nil {
		t.Fatal(err)
	}
	await(t, q, id1, StateDone)
}

func TestImportRetries(t *testing.T) {
	e := newEnv(t)
	e.core.importFn = func(_ context.Context, n int, c importCall) (addonkit.ImportResult, error) {
		switch n {
		case 1:
			return addonkit.ImportResult{}, errors.New("connection refused")
		case 2:
			return addonkit.ImportResult{}, nil // nothing listed
		}
		return e.core.imported(c, 12), nil
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateDone); j.LibraryItemID != 12 {
		t.Errorf("item %d", j.LibraryItemID)
	}
	if n := len(e.core.calls()); n != 3 {
		t.Errorf("%d imports", n)
	}
}

func TestImportGivesUp(t *testing.T) {
	e := newEnv(t)
	e.core.importFn = func(_ context.Context, n int, c importCall) (addonkit.ImportResult, error) {
		if n <= 3 {
			return addonkit.ImportResult{}, &addonkit.APIError{Status: 500}
		}
		return e.core.imported(c, 12), nil
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeOther {
		t.Errorf("code %q", j.ErrorCode)
	}
	if n := len(e.core.calls()); n != 3 { // once and after each wait
		t.Errorf("%d imports", n)
	}
	wantThere(t, e.published(id1))
	if _, err := q.Retry(id1, Actor{UID: "u7"}); err != nil {
		t.Fatal(err)
	}
	await(t, q, id1, StateDone)
	if n := len(e.tool.requests()); n != 1 {
		t.Errorf("%d downloads", n)
	}
}

func TestImportUnknownOwner(t *testing.T) {
	for name, refusals := range map[string]int{"at once": 1, "and then busy": 2} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.deps.Backoff = []time.Duration{time.Millisecond}
			e.core.importFn = func(_ context.Context, n int, c importCall) (addonkit.ImportResult, error) {
				if n <= refusals {
					return addonkit.ImportResult{}, &addonkit.APIError{Status: 400, Message: "no such profile"}
				}
				return e.core.imported(c, 12), nil
			}
			q := e.open()
			e.add(q, id1)
			e.run(q)
			if j := await(t, q, id1, StateDone); j.OwnerID != 7 {
				t.Errorf("owner %d", j.OwnerID)
			}
			var owners []int64
			for _, c := range e.core.calls() {
				owners = append(owners, c.owner)
			}
			want := []int64{7, 0, 0}[:refusals+1]
			if !slices.Equal(owners, want) {
				t.Errorf("owners %v", owners)
			}
		})
	}
}

func TestImportMissing(t *testing.T) {
	for name, answer := range map[string]func(path string) addonkit.ImportResult{
		"missing": func(p string) addonkit.ImportResult { return addonkit.ImportResult{Missing: []string{p}} },
		"taken":   func(p string) addonkit.ImportResult { return addonkit.ImportResult{Taken: []string{p}} },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.core.importFn = func(_ context.Context, _ int, c importCall) (addonkit.ImportResult, error) {
				return answer(c.paths[0]), nil
			}
			q := e.open()
			e.add(q, id1)
			e.run(q)
			if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeOther {
				t.Errorf("code %q", j.ErrorCode)
			}
			if n := len(e.core.calls()); n != 1 {
				t.Errorf("%d imports", n)
			}
		})
	}
}

// The library may spell the path its own way.
func TestImportOtherSpelling(t *testing.T) {
	e := newEnv(t)
	e.core.importFn = func(context.Context, int, importCall) (addonkit.ImportResult, error) {
		return addonkit.ImportResult{Files: []addonkit.ImportedFile{{Path: "/real/path.mp4", ItemID: 31}}}, nil
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateDone); j.LibraryItemID != 31 {
		t.Errorf("item %d", j.LibraryItemID)
	}
}

// untilStopped is a download that goes on until it is stopped, and then takes a
// moment to end.
func untilStopped(t *testing.T, ended *bool) func(context.Context, int, downloader.DownloadRequest, func(downloader.Progress)) error {
	return func(ctx context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		put(t, filepath.Join(r.Dir, "video.f1.mp4.part"), "part")
		<-ctx.Done()
		time.Sleep(30 * time.Millisecond)
		if ended != nil {
			*ended = true
		}
		return ctx.Err()
	}
}

func downloading(t *testing.T, e *env, id string) {
	t.Helper()
	eventually(t, "a download of "+id, func() bool {
		_, err := os.Stat(filepath.Join(e.work(id), "video.f1.mp4.part"))
		return err == nil
	})
}

func TestShutdownKeepsState(t *testing.T) {
	for name, failure := range map[string]error{
		"the context's error": nil,
		"the tool's error":    &downloader.Error{Code: downloader.CodeOther, Line: "signal: terminated"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ended := false
			wait := untilStopped(t, &ended)
			e.tool.download = func(ctx context.Context, n int, r downloader.DownloadRequest, on func(downloader.Progress)) error {
				err := wait(ctx, n, r, on)
				if failure != nil {
					return failure
				}
				return err
			}
			q := e.open()
			e.add(q, id1)
			stop := e.run(q)
			downloading(t, e, id1)
			stop()
			if !ended {
				t.Error("the worker ended before the download did")
			}
			saved, ok := e.saved(id1)
			if !ok || saved.State != StateDownloading || saved.ErrorCode != "" {
				t.Errorf("saved %+v", saved)
			}
			if j, _ := q.Get(id1); j.State != StateDownloading || j.ErrorCode != "" {
				t.Errorf("job %+v", j)
			}
		})
	}
}

func TestRestartResumes(t *testing.T) {
	e := newEnv(t)
	e.tool.download = untilStopped(t, nil)
	q := e.open()
	e.add(q, id1)
	stop := e.run(q)
	downloading(t, e, id1)
	stop()

	var order []string
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		order = append(order, r.ID)
		if r.ID == id1 {
			wantContent(t, filepath.Join(r.Dir, "video.f1.mp4.part"), "part")
		}
		return writeVideo(r)
	}
	q = e.open()
	if j, ok := q.Get(id1); !ok || j.State != StateQueued || j.ErrorCode != "" {
		t.Fatalf("reopened %+v", j)
	}
	wantThere(t, filepath.Join(e.work(id1), "video.f1.mp4.part"))
	e.add(q, id2)
	stop = e.run(q)
	await(t, q, id2, StateDone)
	stop()
	if !slices.Equal(order, []string{id1, id2}) {
		t.Errorf("order %q", order)
	}
}

// Stopped between the end of the download and the move into the library.
func TestRestartAfterDownload(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.tool.ffmpeg = cancel // the worker is stopped while it puts the folder together
	e.add(q, id1)
	q.Run(ctx)
	if saved, _ := e.saved(id1); saved.State != StateProcessing || saved.ErrorCode != "" {
		t.Fatalf("saved %+v", saved)
	}
	if got := folders(t, e.root); len(got) != 0 || len(e.core.calls()) != 0 {
		t.Fatalf("published %q", got)
	}
	e.tool.ffmpeg = nil
	q = e.open()
	e.run(q)
	await(t, q, id1, StateDone)
	if n := len(e.tool.requests()); n != 1 {
		t.Errorf("%d downloads", n)
	}
	wantContent(t, e.published(id1), "video "+selector(t, 1080))
}

func TestRestartImporting(t *testing.T) {
	e := newEnv(t)
	e.core.importFn = func(ctx context.Context, _ int, _ importCall) (addonkit.ImportResult, error) {
		<-ctx.Done()
		return addonkit.ImportResult{}, ctx.Err()
	}
	q := e.open()
	e.add(q, id1)
	stop := e.run(q)
	eventually(t, "an import", func() bool { return len(e.core.calls()) == 1 })
	stop()
	if saved, _ := e.saved(id1); saved.State != StateImporting || saved.ErrorCode != "" {
		t.Fatalf("saved %+v", saved)
	}
	e.core.importFn = nil
	q = e.open()
	if _, err := q.Cancel(id1, Actor{IsAdmin: true}); !errors.Is(err, ErrBusy) {
		t.Errorf("Cancel: %v", err)
	}
	e.add(q, id2)
	e.run(q)
	await(t, q, id2, StateDone)
	await(t, q, id1, StateDone)
	calls := e.core.calls()
	// the import that was cut short goes first
	if len(calls) != 3 || calls[1].ref != Ref(id1) || len(e.tool.requests()) != 2 {
		t.Errorf("imports %+v, downloads %d", calls, len(e.tool.requests()))
	}
}

func TestRestartImportingFolderGone(t *testing.T) {
	e := newEnv(t)
	e.store(Job{VideoID: id1, Height: 1080, State: StateImporting, Root: e.root,
		Folder: library.Name("Title "+id1, id1), Selector: selector(t, 1080), Fetched: true})
	q := e.open()
	if j, _ := q.Get(id1); j.State != StateImporting {
		t.Errorf("reopened %+v", j)
	}
	e.run(q)
	await(t, q, id1, StateDone)
	if n := len(e.tool.requests()); n != 1 {
		t.Errorf("%d downloads", n)
	}
	wantThere(t, e.published(id1))
}

// Stopped halfway into a folder that was left behind: the video is still in the
// work folder and is not downloaded again.
func TestRestartImportingHalfPublished(t *testing.T) {
	e := newEnv(t)
	name := library.Name("Title "+id1, id1)
	put(t, filepath.Join(e.work(id1), "out", name+".mp4"), "finished")
	put(t, filepath.Join(e.root, "Weblink", name, name+".nfo"), "moved")
	e.store(Job{VideoID: id1, Height: 1080, State: StateImporting, Root: e.root,
		Folder: name, Selector: selector(t, 1080), Fetched: true})
	q := e.open()
	e.run(q)
	await(t, q, id1, StateDone)
	if n := len(e.tool.requests()); n != 0 {
		t.Errorf("%d downloads", n)
	}
	wantContent(t, e.published(id1), "finished")
	wantGone(t, e.work(id1))
}

func TestProgress(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	const size = float64(videoBytes + audioBytes)
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, on func(downloader.Progress)) error {
		for _, step := range []struct {
			p        downloader.Progress
			done     int64
			fraction float64
		}{
			{downloader.Progress{Format: "137", Done: 500, Total: 4000}, 500, 500 / size},
			{downloader.Progress{Format: "137", Done: 4000, Total: 4000}, 4000, 4000 / size},
			{downloader.Progress{Format: "140", Done: 100, Total: 1000}, 4100, 4100 / size},
			{downloader.Progress{Format: "140", Done: 50, Total: 1000}, 4100, 4100 / size},    // never back
			{downloader.Progress{Format: "140", Done: 1000, Total: 5000}, 5000, 4100 / size},  // 5000/9000 is less
			{downloader.Progress{Format: "140", Done: 4500, Total: 5000}, 8500, 8500 / 9000.}, // more than thought
			{downloader.Progress{Format: "140", Done: 6000, Total: 6000}, 10000, 0.99},
			{downloader.Progress{Format: "x", Done: 90000, Total: 90000}, 100000, 0.99},
		} {
			on(step.p)
			j, _ := q.Get(id1)
			if j.State != StateDownloading || j.Done != step.done || j.Fraction != step.fraction {
				t.Errorf("after %+v: %s, done %d, fraction %v; want %d, %v",
					step.p, j.State, j.Done, j.Fraction, step.done, step.fraction)
			}
		}
		return writeVideo(r)
	}
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)
}

// Progress is written down at most every 15 s.
func TestProgressSaved(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, on func(downloader.Progress)) error {
		savedAfter := func(done, want int64) {
			on(downloader.Progress{Format: "1", Done: done, Total: 6000})
			if j, _ := e.saved(id1); j.Done != want {
				t.Errorf("after %d: saved %d, want %d", done, j.Done, want)
			}
		}
		savedAfter(10, 0)
		e.clock.advance(14 * time.Second)
		savedAfter(20, 0)
		e.clock.advance(time.Second)
		savedAfter(30, 30)
		savedAfter(40, 30)
		return writeVideo(r)
	}
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)
}

func TestEvents(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, on func(downloader.Progress)) error {
		for done := range int64(3) {
			on(downloader.Progress{Format: "1", Done: done + 1, Total: 100})
		}
		e.clock.advance(999 * time.Millisecond)
		on(downloader.Progress{Format: "1", Done: 10, Total: 100})
		e.clock.advance(time.Millisecond)
		on(downloader.Progress{Format: "1", Done: 11, Total: 100})
		on(downloader.Progress{Format: "1", Done: 12, Total: 100})
		return writeVideo(r)
	}
	e.add(q, id1)
	stop := e.run(q)
	await(t, q, id1, StateDone)
	stop()
	// queued, downloading, processing, importing, done; and of the progress
	// the one call that came a second after the event before it
	const want = 6
	eventually(t, "the events", func() bool { return e.core.eventCount() >= want })
	time.Sleep(50 * time.Millisecond)
	e.core.mu.Lock()
	defer e.core.mu.Unlock()
	if len(e.core.events) != want {
		t.Errorf("%d events, want %d", len(e.core.events), want)
	}
	for i, data := range e.core.events {
		if m, ok := data.(map[string]any); !ok || m == nil || len(m) != 0 || e.core.names[i] != "progress" {
			t.Errorf("event %q %#v", e.core.names[i], data)
		}
	}
}

// The running tool holds the download lock, which names its process group.
func TestDownloadHoldsLock(t *testing.T) {
	e := newEnv(t)
	path := filepath.Join(e.dir, "download.lock")
	put(t, path, "999999\n") // of an earlier download
	free := func() bool {
		f, err := os.Open(path)
		if err != nil {
			t.Error(err)
			return false
		}
		defer f.Close()
		return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	}
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		wantContent(t, path, "")
		if r.Lock == nil || r.Started == nil {
			t.Error("no lock or no Started")
			return writeVideo(r)
		}
		r.Started(4242)
		wantContent(t, path, strconv.Itoa(4242)+"\n")
		if free() {
			t.Error("the lock is free during the download")
		}
		return writeVideo(r)
	}
	e.tool.ffmpeg = func() {
		// the group is gone: nothing to be killed for
		wantContent(t, path, "")
		if free() {
			t.Error("the lock is free while the work folder is in use")
		}
	}
	e.core.importFn = func(_ context.Context, _ int, c importCall) (addonkit.ImportResult, error) {
		if !free() {
			t.Error("the lock is held during the import")
		}
		return e.core.imported(c, 1), nil
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)
}

// Another instance downloads: this one waits.
func TestRunWaitsForOtherInstance(t *testing.T) {
	e := newEnv(t)
	other, err := Lock(context.Background(), filepath.Join(e.dir, "download.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	put(t, filepath.Join(e.work(id2), "video.mp4.part"), "being written")
	q := e.open()
	e.add(q, id1)
	e.run(q)
	time.Sleep(200 * time.Millisecond)
	if n := len(e.tool.requests()); n != 0 || stateOf(q, id1) != StateQueued {
		t.Errorf("%d downloads, %s", n, stateOf(q, id1))
	}
	wantThere(t, e.work(id2))
	other.Close()
	await(t, q, id1, StateDone)
}

// A job that waits for the other instance can be cancelled, and the worker
// stopped.
func TestCancelWhileWaitingForOtherInstance(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	stop := e.run(q)
	e.add(q, id2)
	await(t, q, id2, StateDone) // the worker is past its start
	other := held(t, filepath.Join(e.dir, "download.lock"))
	e.add(q, id1)
	time.Sleep(100 * time.Millisecond)
	if stateOf(q, id1) != StateQueued {
		t.Errorf("state %s", stateOf(q, id1))
	}
	if _, err := q.Cancel(id1, Actor{UID: "u7"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.Get(id1); ok {
		t.Error("the job is there")
	}
	e.add(q, id3)
	time.Sleep(50 * time.Millisecond)
	stop()
	other.Close()
	if n := len(e.tool.requests()); n != 1 || stateOf(q, id3) != StateQueued {
		t.Errorf("%d downloads, %s", n, stateOf(q, id3))
	}
}

func TestRunCleansLeftovers(t *testing.T) {
	e := newEnv(t)
	e.deps.TmpDir = t.TempDir()
	old := filepath.Join(e.deps.TmpDir, "_MEIold")
	fresh := filepath.Join(e.deps.TmpDir, "_MEIfresh")
	put(t, filepath.Join(old, "lib"), "x")
	put(t, filepath.Join(fresh, "lib"), "x") // of a question about a video
	longAgo := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, longAgo, longAgo); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(e.work(id1), "video.mp4.part"), "kept")
	put(t, filepath.Join(e.work(id2), "video.mp4.part"), "nobody's")
	e.store(Job{VideoID: id1, Height: 1080, State: StateError, ErrorCode: downloader.CodeStalled, Root: e.root,
		UpdatedAt: e.clock.Now()})
	q := e.open()
	e.run(q)
	eventually(t, "the clean-up", func() bool {
		_, err := os.Lstat(e.work(id2))
		return errors.Is(err, fs.ErrNotExist)
	})
	wantThere(t, e.work(id1))
	wantGone(t, old)
	wantThere(t, fresh)
}

// The movies folder is not known at the start: the first job cleans.
func TestCleansOnceTheFolderIsKnown(t *testing.T) {
	e := newEnv(t)
	e.core.setRoot("")
	put(t, filepath.Join(e.work(id2), "video.mp4.part"), "nobody's")
	q := e.open()
	e.run(q)
	e.add(q, id1)
	await(t, q, id1, StateError)
	wantThere(t, e.work(id2))
	e.core.setRoot(e.root)
	if _, err := q.Retry(id1, Actor{UID: "u7"}); err != nil {
		t.Fatal(err)
	}
	await(t, q, id1, StateDone)
	wantGone(t, e.work(id2))
}
