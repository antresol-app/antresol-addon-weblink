package queue

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
)

// entries is how many things the folder holds.
func entries(t *testing.T, dir string) int {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// mark is the file that marks the movies disk, remembered the one in the data
// folder that holds the same id.
func (e *env) mark() string       { return filepath.Join(e.root, "Weblink", ".disk-id") }
func (e *env) remembered() string { return filepath.Join(e.dir, "disk-id") }

// keep is the file that stands in the addon's folder with the mark.
func (e *env) keep() string { return filepath.Join(e.root, "Weblink", ".incoming", "keep") }

// idIn is the id the file at path holds.
func idIn(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(b))
	if len(id) < 16 {
		t.Fatalf("%s holds %q, want a random id", path, b)
	}
	return id
}

// published is a running queue that has published its first video.
func published(t *testing.T, e *env) *Queue {
	t.Helper()
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)
	return q
}

// unmount puts the disk of the movies folder aside, leaving the empty folder it
// was mounted on; mount brings it back.
func (e *env) unmount() (mount func()) {
	e.t.Helper()
	away := e.root + "-away"
	if err := os.Rename(e.root, away); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Mkdir(e.root, 0o755); err != nil {
		e.t.Fatal(err)
	}
	return func() {
		e.t.Helper()
		if err := os.RemoveAll(e.root); err != nil {
			e.t.Fatal(err)
		}
		if err := os.Rename(away, e.root); err != nil {
			e.t.Fatal(err)
		}
	}
}

// refused waits for the job to fail for the folder, for this reason.
func refused(t *testing.T, q *Queue, id string, why downloader.Reason) {
	t.Helper()
	if j := await(t, q, id, StateError); j.ErrorCode != downloader.CodeNoFolder || j.ErrorReason != why {
		t.Errorf("code %q, reason %q; want %q, %q", j.ErrorCode, j.ErrorReason, downloader.CodeNoFolder, why)
	}
}

func retry(t *testing.T, q *Queue, id string) {
	t.Helper()
	if j, err := q.Retry(id, Actor{IsAdmin: true}); err != nil || j.ErrorReason != "" {
		t.Fatalf("Retry: %+v, %v", j, err)
	}
}

// Before anything is published, a disk that is not mounted shows as the empty
// folder it mounts on.
func TestEmptyMoviesFolder(t *testing.T) {
	e := newEnv(t)
	mount := e.unmount()
	q := e.open()
	e.add(q, id1)
	e.run(q)
	refused(t, q, id1, downloader.ReasonEmptyFolder)
	if n := entries(t, e.root); n != 0 || len(e.tool.requests()) != 0 {
		t.Errorf("%d things written, %d downloads", n, len(e.tool.requests()))
	}
	wantGone(t, e.remembered())
	if saved, _ := e.saved(id1); saved.ErrorReason != downloader.ReasonEmptyFolder {
		t.Errorf("saved %+v", saved)
	}

	mount()
	retry(t, q, id1)
	if j := await(t, q, id1, StateDone); j.ErrorReason != "" {
		t.Errorf("job %+v", j)
	}
}

// The disk goes away while the site is asked: nothing is written.
func TestDiskGoneDuringLookup(t *testing.T) {
	e := newEnv(t)
	e.videos.get = func(id string) (*video.Info, error) {
		if err := os.RemoveAll(filepath.Join(e.root, filepath.Dir(film))); err != nil {
			t.Error(err)
		}
		return info(id, 1080), nil
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	refused(t, q, id1, downloader.ReasonEmptyFolder)
	if n := entries(t, e.root); n != 0 || len(e.tool.requests()) != 0 {
		t.Errorf("%d things written, %d downloads", n, len(e.tool.requests()))
	}
}

func TestFirstPublishMarksTheDisk(t *testing.T) {
	e := newEnv(t)
	failed := true
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		if failed {
			failed = false
			return &downloader.Error{Code: downloader.CodeStalled}
		}
		return writeVideo(r)
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateError)
	// nothing has been published
	wantGone(t, e.remembered())
	wantGone(t, e.mark())
	wantGone(t, e.keep())

	e.add(q, id1)
	await(t, q, id1, StateDone)
	id := idIn(t, e.mark())
	if got := idIn(t, e.remembered()); got != id {
		t.Errorf("remembered %q, the disk is marked %q", got, id)
	}
	// the mark is a file of the library's, readable as the others are
	if st, err := os.Stat(e.mark()); err != nil || st.Mode().Perm() != 0o644 {
		t.Errorf("the mark: %v, %v", st, err)
	}

	// what comes later goes where the mark is, and leaves it
	e.add(q, id2)
	await(t, q, id2, StateDone)
	if idIn(t, e.mark()) != id || idIn(t, e.remembered()) != id {
		t.Error("the id has changed")
	}

	// beside the mark a file the server sees: without one it would trash the
	// whole folder, the mark with it, along with the only video in it
	if st, err := os.Stat(e.keep()); err != nil || st.Size() != 0 || st.Mode().Perm() != 0o644 {
		t.Errorf("the file that keeps the folder: %v, %v", st, err)
	}

	// another addon's data folder, another id
	other := newEnv(t)
	published(t, other)
	if idIn(t, other.mark()) == id {
		t.Error("the id is not random")
	}
}

// A restart changes nothing, whatever the system calls the disk by now: what an
// earlier build noted of its device number counts no more.
func TestRestartKeepsTheDisk(t *testing.T) {
	e := newEnv(t)
	q := e.open()
	e.add(q, id1)
	stop := e.run(q)
	await(t, q, id1, StateDone)
	stop()
	id := idIn(t, e.mark())
	put(t, filepath.Join(e.dir, "movies.disk"), "12345\n")

	q = e.open()
	e.run(q)
	e.add(q, id2)
	await(t, q, id2, StateDone)
	if idIn(t, e.mark()) != id || idIn(t, e.remembered()) != id {
		t.Error("the id has changed")
	}
}

// A missing file that keeps the folder is made again where the mark is the
// remembered one: before a download, and at the start, whose clean-up of the
// work folders leaves it.
func TestKeepIsMadeAgain(t *testing.T) {
	for name, gone := range map[string]string{"the file": "keep", "the work folders": ""} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			q := e.open()
			e.add(q, id1)
			stop := e.run(q)
			await(t, q, id1, StateDone)
			remove := func() {
				if err := os.RemoveAll(filepath.Join(filepath.Dir(e.keep()), gone)); err != nil {
					t.Fatal(err)
				}
			}
			remove()
			e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
				wantThere(t, e.keep())
				return writeVideo(r)
			}
			e.add(q, id2)
			await(t, q, id2, StateDone)
			stop()
			wantContent(t, e.keep(), "")

			remove()
			put(t, filepath.Join(e.work(id3), "video.mp4.part"), "nobody's")
			e.run(e.open())
			eventually(t, "the start", func() bool {
				_, err := os.Lstat(e.work(id3))
				return errors.Is(err, fs.ErrNotExist)
			})
			wantContent(t, e.keep(), "")
		})
	}
}

// Once a video is published, the folder the disk was mounted on is refused,
// whether the system disk has something in it or not.
func TestUnmountedDisk(t *testing.T) {
	for name, left := range map[string]string{"empty": "", "something on the system disk": "note.txt",
		"an empty folder of the addon": "Weblink/.incoming/left"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			q := published(t, e)
			mount := e.unmount()
			if left != "" {
				put(t, filepath.Join(e.root, left), "x")
			}
			before := entries(t, e.root)
			e.add(q, id2)
			refused(t, q, id2, downloader.ReasonOtherDisk)
			wantGone(t, e.work(id2))
			wantGone(t, e.mark())
			wantGone(t, e.keep())
			if n := entries(t, e.root); n != before || len(e.tool.requests()) != 1 {
				t.Errorf("%d things there, were %d; %d downloads", n, before, len(e.tool.requests()))
			}

			mount()
			retry(t, q, id2)
			await(t, q, id2, StateDone)
		})
	}
}

// Another disk has no mark, or another one; a copy of the disk has this one.
func TestReplacedDisk(t *testing.T) {
	for name, mark := range map[string]string{"no mark": "", "another mark": "SOMEOTHERDISKSID0000000000\n",
		"an empty mark": "\n"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			q := published(t, e)
			id := idIn(t, e.mark())
			e.unmount()
			put(t, filepath.Join(e.root, film), "film")
			if mark != "" {
				put(t, e.mark(), mark)
			}
			e.add(q, id2)
			refused(t, q, id2, downloader.ReasonOtherDisk)
			if len(e.tool.requests()) != 1 {
				t.Error("downloaded")
			}
			wantGone(t, e.work(id2))
			wantGone(t, e.keep()) // nothing is made on another disk
			if got := idIn(t, e.remembered()); got != id {
				t.Errorf("remembered %q now", got)
			}

			put(t, e.mark(), id+"\n") // the mark was copied along
			retry(t, q, id2)
			await(t, q, id2, StateDone)
		})
	}
}

// With the remembered id gone, the folder counts as one nothing has been
// published in: it has to hold something, and the next video marks it.
func TestResetAcceptsAnotherDisk(t *testing.T) {
	e := newEnv(t)
	q := published(t, e)
	id := idIn(t, e.mark())
	e.unmount()
	e.add(q, id2)
	refused(t, q, id2, downloader.ReasonOtherDisk)

	if err := os.Remove(e.remembered()); err != nil {
		t.Fatal(err)
	}
	retry(t, q, id2)
	refused(t, q, id2, downloader.ReasonEmptyFolder) // a new disk with nothing on it

	put(t, filepath.Join(e.root, film), "film")
	retry(t, q, id2)
	await(t, q, id2, StateDone)
	got := idIn(t, e.mark())
	if got == id || idIn(t, e.remembered()) != got {
		t.Errorf("marked %q (before %q), remembered %q", got, id, idIn(t, e.remembered()))
	}
}

// The disk changes during the download: nothing is published.
func TestDiskChangedBeforePublish(t *testing.T) {
	e := newEnv(t)
	e.tool.download = func(_ context.Context, n int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		if n == 2 {
			if err := os.Remove(e.mark()); err != nil {
				t.Error(err)
			}
		}
		return writeVideo(r)
	}
	q := published(t, e)
	e.add(q, id2)
	refused(t, q, id2, downloader.ReasonOtherDisk)
	if got := folders(t, e.root); len(got) != 1 || len(e.core.calls()) != 1 {
		t.Errorf("published %q, imports %v", got, e.core.calls())
	}
	wantThere(t, e.work(id2))
	wantGone(t, e.mark())
}

// A remembered file that names no disk allows nothing.
func TestUnreadableDiskFile(t *testing.T) {
	e := newEnv(t)
	put(t, e.remembered(), "\n")
	put(t, e.mark(), "\n")
	q := e.open()
	e.add(q, id1)
	e.run(q)
	if j := await(t, q, id1, StateError); j.ErrorCode != downloader.CodeOther {
		t.Errorf("code %q", j.ErrorCode)
	}
	if len(e.tool.requests()) != 0 {
		t.Error("downloaded")
	}
	wantGone(t, e.work(id1))
}
