package library

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

var testMeta = Meta{ID: testID, Title: "A [4K] title", Channel: "c", UploadDate: "20240307", Description: "d"}

const testName = "A [4K] title [" + testID + "]"

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// files is what dir holds, at any depth: path below dir to content.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		got[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantFiles(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	if got := files(t, dir); !maps.Equal(got, want) {
		t.Errorf("%s holds %q, want %q", dir, got, want)
	}
}

func wantGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is there (%v)", path, err)
	}
}

func wantMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Errorf("%s has mode %o, want %o", path, info.Mode().Perm(), want)
	}
}

// strictUmask runs the test with a umask that hides every new file from others.
func strictUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })
}

// recordRenames notes the targets of the renames into the library; fail (may be
// nil) says which of them do not happen.
func recordRenames(t *testing.T, fail func(to string) bool) *[]string {
	var done []string
	old := rename
	t.Cleanup(func() { rename = old })
	rename = func(from, to string) error {
		if fail != nil && fail(to) {
			return errors.New("the disk says no")
		}
		err := old(from, to)
		if err == nil {
			done = append(done, to)
		}
		return err
	}
	return &done
}

// assembled is a movies folder and a work folder in it, ready to be published.
func assembled(t *testing.T) (root, work string) {
	t.Helper()
	root = t.TempDir()
	work = WorkDir(root, testID)
	put(t, filepath.Join(work, "video.mp4"), "movie")
	put(t, filepath.Join(work, "thumb.jpg"), "thumb")
	put(t, filepath.Join(work, "video.f137.mp4.part"), "scrap")
	ffmpeg := plain(fakeFFmpeg(t, `printf poster >"$dst"`))
	if err := Assemble(context.Background(), ffmpeg, work, testName, testMeta, "en"); err != nil {
		t.Fatal(err)
	}
	return root, work
}

func complete() map[string]string {
	return map[string]string{
		testName + ".mp4": "movie",
		testName + ".nfo": string(NFO(testMeta, "en")),
		"poster.jpg":      "poster",
		"fanart.jpg":      "thumb",
	}
}

func TestWorkDir(t *testing.T) {
	want := filepath.Join("/m", "Weblink", ".incoming", testID)
	if got := WorkDir("/m", testID); got != want {
		t.Errorf("WorkDir = %q, want %q", got, want)
	}
}

func TestAssemble(t *testing.T) {
	strictUmask(t)
	work := t.TempDir()
	put(t, filepath.Join(work, "video.mp4"), "movie")
	os.Chmod(filepath.Join(work, "video.mp4"), 0o600)
	put(t, filepath.Join(work, "thumb.jpg"), "thumb")
	ffmpeg := plain(fakeFFmpeg(t, `printf poster >"$dst"`))
	if err := Assemble(context.Background(), ffmpeg, work, testName, testMeta, "ru"); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(work, "out")
	want := complete()
	want[testName+".nfo"] = string(NFO(testMeta, "ru"))
	wantFiles(t, out, want)
	wantGone(t, filepath.Join(work, "video.mp4"))
	wantMode(t, out, 0o755)
	for name := range want {
		wantMode(t, filepath.Join(out, name), 0o644)
	}
}

func TestAssembleWithoutPictures(t *testing.T) {
	bare := map[string]string{testName + ".mp4": "movie", testName + ".nfo": string(NFO(testMeta, "en"))}
	withFanart := maps.Clone(bare)
	withFanart["fanart.jpg"] = "thumb"
	for _, c := range []struct {
		name, ffmpeg string
		thumb        bool
		want         map[string]string
		logged       string
	}{
		{"no thumbnail", fakeFFmpeg(t, `printf poster >"$dst"`), false, bare, ""},
		{"failing ffmpeg", fakeFFmpeg(t, `printf half >"$dst"; echo boom >&2; exit 1`), true, withFanart, "boom"},
		{"no ffmpeg", "", true, withFanart, ""},
		{"missing ffmpeg", "/nowhere/ffmpeg", true, withFanart, "/nowhere/ffmpeg"},
	} {
		t.Run(c.name, func(t *testing.T) {
			logged := captureLog(t)
			work := t.TempDir()
			put(t, filepath.Join(work, "video.mp4"), "movie")
			if c.thumb {
				put(t, filepath.Join(work, "thumb.jpg"), "thumb")
			}
			if err := Assemble(context.Background(), plain(c.ffmpeg), work, testName, testMeta, "en"); err != nil {
				t.Fatal(err)
			}
			wantFiles(t, filepath.Join(work, "out"), c.want)
			if c.logged == "" && logged.Len() != 0 || !strings.Contains(logged.String(), c.logged) {
				t.Errorf("log %q, want %q in it", logged, c.logged)
			}
		})
	}
}

func TestAssembleWithoutVideo(t *testing.T) {
	work := t.TempDir()
	put(t, filepath.Join(work, "thumb.jpg"), "thumb")
	put(t, filepath.Join(work, "video.mp4.part"), "half")
	if err := Assemble(context.Background(), nil, work, testName, testMeta, "en"); err == nil {
		t.Error("no error")
	}
	// a work folder that is not there is not made: the disk may be away
	root := filepath.Join(t.TempDir(), "movies")
	if err := Assemble(context.Background(), nil, WorkDir(root, testID), testName, testMeta, "en"); err == nil {
		t.Error("no error")
	}
	wantGone(t, root)
}

func TestAssembleDropsLeftovers(t *testing.T) {
	work := t.TempDir()
	put(t, filepath.Join(work, "video.mp4"), "movie")
	for _, name := range []string{"Old [x].mp4", "Old [x].nfo", "poster.jpg", "fanart.jpg", "deeper/file"} {
		put(t, filepath.Join(work, "out", name), "old")
	}
	if err := Assemble(context.Background(), nil, work, testName, testMeta, "en"); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, filepath.Join(work, "out"),
		map[string]string{testName + ".mp4": "movie", testName + ".nfo": string(NFO(testMeta, "en"))})
	wantGone(t, filepath.Join(work, "out", "deeper"))
}

// An assembly that never reached the library has the video in out already,
// perhaps under an older title.
func TestAssembleAgain(t *testing.T) {
	for _, old := range []string{"Old title [" + testID + "]", testName} {
		work := t.TempDir()
		put(t, filepath.Join(work, "out", old+".mp4"), "movie")
		put(t, filepath.Join(work, "out", old+".nfo"), "old")
		put(t, filepath.Join(work, "out", "poster.jpg"), "old")
		put(t, filepath.Join(work, "thumb.jpg"), "thumb")
		ffmpeg := plain(fakeFFmpeg(t, `printf poster >"$dst"`))
		if err := Assemble(context.Background(), ffmpeg, work, testName, testMeta, "en"); err != nil {
			t.Fatal(err)
		}
		wantFiles(t, filepath.Join(work, "out"), complete())
	}
}

func TestAssembleStopped(t *testing.T) {
	captureLog(t)
	work := t.TempDir()
	put(t, filepath.Join(work, "video.mp4"), "movie")
	put(t, filepath.Join(work, "thumb.jpg"), "thumb")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Assemble(ctx, plain(fakeFFmpeg(t, `printf poster >"$dst"`)), work, testName, testMeta, "en")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want %v", err, context.Canceled)
	}
	// the video stays for the next try
	if b, _ := os.ReadFile(filepath.Join(work, "video.mp4")); string(b) != "movie" {
		t.Errorf("video.mp4 holds %q", b)
	}
}

func TestPublish(t *testing.T) {
	strictUmask(t)
	root, work := assembled(t)
	renames := recordRenames(t, nil)
	video, err := Publish(work, root, testName)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "Weblink", testName)
	if want := filepath.Join(target, testName+".mp4"); video != want {
		t.Errorf("video %q, want %q", video, want)
	}
	// the folder appears at once, whole
	if !slices.Equal(*renames, []string{target}) {
		t.Errorf("renames %q", *renames)
	}
	wantFiles(t, target, complete())
	wantMode(t, target, 0o755)
	wantGone(t, work)
}

func TestPublishMakesItsFolder(t *testing.T) {
	strictUmask(t)
	root := t.TempDir()
	work := filepath.Join(t.TempDir(), "work")
	put(t, filepath.Join(work, "out", testName+".mp4"), "movie")
	put(t, filepath.Join(work, "out", testName+".nfo"), "nfo")
	if _, err := Publish(work, root, testName); err != nil {
		t.Fatal(err)
	}
	wantMode(t, filepath.Join(root, "Weblink"), 0o755)
}

func TestPublishIntoLeftover(t *testing.T) {
	root, work := assembled(t)
	target := filepath.Join(root, "Weblink", testName)
	put(t, filepath.Join(target, testName+".nfo"), "old")
	put(t, filepath.Join(target, "poster.jpg"), "old")
	put(t, filepath.Join(target, "note.txt"), "mine")
	renames := recordRenames(t, nil)
	video, err := Publish(work, root, testName)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(target, testName+".mp4"); video != want {
		t.Errorf("video %q, want %q", video, want)
	}
	// the video comes last: a scan never sees it without its .nfo
	var order []string
	for _, to := range *renames {
		order = append(order, strings.TrimPrefix(to, target+string(filepath.Separator)))
	}
	if want := []string{testName + ".nfo", "poster.jpg", "fanart.jpg", testName + ".mp4"}; !slices.Equal(order, want) {
		t.Errorf("order %q, want %q", order, want)
	}
	want := complete()
	want["note.txt"] = "mine"
	wantFiles(t, target, want)
	wantGone(t, work)
}

func TestPublishIntoLeftoverWithoutPictures(t *testing.T) {
	root, work := assembled(t)
	os.Remove(filepath.Join(work, "out", "poster.jpg"))
	os.Remove(filepath.Join(work, "out", "fanart.jpg"))
	target := filepath.Join(root, "Weblink", testName)
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(work, root, testName); err != nil {
		t.Fatal(err)
	}
	want := complete()
	delete(want, "poster.jpg")
	delete(want, "fanart.jpg")
	wantFiles(t, target, want)
}

// When a file cannot be moved the video does not appear, and the next try
// finishes the work.
func TestPublishIntoLeftoverFails(t *testing.T) {
	for _, bad := range []string{testName + ".nfo", "poster.jpg", "fanart.jpg", testName + ".mp4"} {
		t.Run(bad, func(t *testing.T) {
			root, work := assembled(t)
			target := filepath.Join(root, "Weblink", testName)
			if err := os.MkdirAll(target, 0o755); err != nil {
				t.Fatal(err)
			}
			failing := true
			recordRenames(t, func(to string) bool { return failing && filepath.Base(to) == bad })
			if video, err := Publish(work, root, testName); err == nil {
				t.Fatalf("no error, video %q", video)
			}
			wantGone(t, filepath.Join(target, testName+".mp4"))
			if b, _ := os.ReadFile(filepath.Join(work, "out", testName+".mp4")); string(b) != "movie" {
				t.Errorf("the work folder's video holds %q", b)
			}
			failing = false
			if _, err := Publish(work, root, testName); err != nil {
				t.Fatal(err)
			}
			wantFiles(t, target, complete())
			wantGone(t, work)
		})
	}
}

func TestPublishKeepsExistingVideo(t *testing.T) {
	for _, ext := range []string{".mp4", ".mkv"} {
		t.Run(ext, func(t *testing.T) {
			root, work := assembled(t)
			target := filepath.Join(root, "Weblink", testName)
			put(t, filepath.Join(target, testName+ext), "theirs")
			put(t, filepath.Join(target, testName+".nfo"), "old")
			renames := recordRenames(t, nil)
			video, err := Publish(work, root, testName)
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(target, testName+ext); video != want {
				t.Errorf("video %q, want %q", video, want)
			}
			if len(*renames) != 0 {
				t.Errorf("renames %q", *renames)
			}
			wantFiles(t, target, map[string]string{testName + ext: "theirs", testName + ".nfo": "old"})
			wantGone(t, work)
		})
	}
}

// Stopped after the folder was moved but before the work folder was removed.
func TestPublishTwice(t *testing.T) {
	root, work := assembled(t)
	first, err := Publish(work, root, testName)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(work, "thumb.jpg"), "thumb")
	second, err := Publish(work, root, testName)
	if err != nil || second != first {
		t.Errorf("again: %q, %v; want %q", second, err, first)
	}
	wantGone(t, work)
}

func TestPublishIncomplete(t *testing.T) {
	for name, remove := range map[string]string{"no video": testName + ".mp4", "no nfo": testName + ".nfo"} {
		t.Run(name, func(t *testing.T) {
			root, work := assembled(t)
			if err := os.Remove(filepath.Join(work, "out", remove)); err != nil {
				t.Fatal(err)
			}
			if video, err := Publish(work, root, testName); err == nil {
				t.Errorf("no error, video %q", video)
			}
			wantGone(t, filepath.Join(root, "Weblink", testName))
			if _, err := os.Stat(filepath.Join(work, "out", "poster.jpg")); err != nil {
				t.Errorf("the work folder: %v", err)
			}
		})
	}
}

// Whatever stands under a video's name is the user's, even when it cannot be
// looked at now: nothing is moved over it.
func TestPublishNeverReplacesWhatCannotBeRead(t *testing.T) {
	away := filepath.Join(t.TempDir(), "disk-that-is-away", "film.mp4")
	for _, ext := range []string{".mp4", ".mkv"} {
		for kind, to := range map[string]string{"a link to nowhere": away, "a link to itself": testName + ext} {
			t.Run(kind+" "+ext, func(t *testing.T) {
				root, work := assembled(t)
				target := filepath.Join(root, "Weblink", testName)
				path := filepath.Join(target, testName+ext)
				if err := os.MkdirAll(target, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(to, path); err != nil {
					t.Fatal(err)
				}
				renames := recordRenames(t, nil)
				if video, err := Publish(work, root, testName); err == nil {
					t.Errorf("no error, video %q", video)
				}
				if len(*renames) != 0 {
					t.Errorf("renames %q", *renames)
				}
				if got, err := os.Readlink(path); err != nil || got != to {
					t.Errorf("the link reads %q, %v", got, err)
				}
				if entries, err := os.ReadDir(target); err != nil || len(entries) != 1 {
					t.Errorf("the folder holds %v, %v", entries, err)
				}
				if b, _ := os.ReadFile(filepath.Join(work, "out", testName+".mp4")); string(b) != "movie" {
					t.Errorf("the work folder's video holds %q", b)
				}
			})
		}
	}
}

func TestMakeWorkDir(t *testing.T) {
	strictUmask(t)
	root := t.TempDir()
	for range 2 { // it may be there already
		if err := MakeWorkDir(root, testID); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"Weblink", "Weblink/.incoming", "Weblink/.incoming/" + testID} {
		wantMode(t, filepath.Join(root, dir), 0o755)
	}
}

func TestMakeWorkDirNeverMakesRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "movies")
	if err := MakeWorkDir(root, testID); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error %v", err)
	}
	wantGone(t, root)
}

func TestMakeWorkDirWantsAnID(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"", "..", "../../x", "short"} {
		if err := MakeWorkDir(root, id); err == nil {
			t.Errorf("MakeWorkDir(%q): no error", id)
		}
	}
	wantGone(t, filepath.Join(root, "Weblink"))
}

func TestDownloadedAndDrop(t *testing.T) {
	for _, c := range []struct {
		name  string
		files []string
		want  bool
	}{
		{"nothing", nil, false},
		{"parts", []string{"video.mp4.part", "video.f137.mp4", "thumb.jpg", "video.temp.mp4"}, false},
		{"downloaded", []string{"video.mp4"}, true},
		{"put together", []string{"out/A [x].mp4", "out/A [x].nfo"}, true},
		{"half put together", []string{"out/A [x].nfo"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			work := filepath.Join(t.TempDir(), "work")
			for _, f := range c.files {
				put(t, filepath.Join(work, f), "x")
			}
			if got := Downloaded(work); got != c.want {
				t.Errorf("Downloaded = %v", got)
			}
			if err := DropDownloaded(work); err != nil {
				t.Fatal(err)
			}
			if Downloaded(work) {
				t.Error("still downloaded after the drop")
			}
			for _, f := range c.files {
				kept := f != "video.mp4" && !strings.HasPrefix(f, "out/")
				if _, err := os.Stat(filepath.Join(work, f)); (err == nil) != kept {
					t.Errorf("%s: kept %v, want %v", f, err == nil, kept)
				}
			}
		})
	}
}

func TestPublishNeverMakesRoot(t *testing.T) {
	_, work := assembled(t)
	root := filepath.Join(t.TempDir(), "movies")
	if video, err := Publish(work, root, testName); err == nil {
		t.Errorf("no error, video %q", video)
	}
	wantGone(t, root)
	if _, err := os.Stat(filepath.Join(work, "out", testName+".mp4")); err != nil {
		t.Errorf("the work folder: %v", err)
	}
}

func TestFind(t *testing.T) {
	const other = "aaaaaaaaaaa"
	old := "[old] title? [x] [" + testID + "]"
	for _, c := range []struct {
		name  string
		files []string
		want  string
	}{
		{"nothing", nil, ""},
		{"an older title", []string{old + "/" + old + ".mp4"}, old + "/" + old + ".mp4"},
		{"remuxed", []string{old + "/" + old + ".mkv"}, old + "/" + old + ".mkv"},
		{"mp4 before mkv", []string{old + "/" + old + ".mkv", old + "/" + old + ".mp4"}, old + "/" + old + ".mp4"},
		{"past a leftover folder", []string{"A [" + testID + "]/poster.jpg", old + "/" + old + ".mp4"}, old + "/" + old + ".mp4"},
		{"other names inside", []string{old + "/other.mp4", old + "/" + old + ".nfo", old + "/" + old + ".webm"}, ""},
		{"a folder for a video", []string{old + "/" + old + ".mp4/file"}, ""},
		{"another id", []string{"t [" + other + "]/t [" + other + "].mp4"}, ""},
		{"the id elsewhere in the name", []string{"t [" + testID + "] 2/t [" + testID + "] 2.mp4"}, ""},
		{"work folders", []string{".incoming/" + testID + "/out/" + old + ".mp4", ".t [" + testID + "]/.t [" + testID + "].mp4"}, ""},
		{"a file", []string{"t [" + testID + "]"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			for _, f := range c.files {
				put(t, filepath.Join(root, "Weblink", f), "x")
			}
			want := ""
			if c.want != "" {
				want = filepath.Join(root, "Weblink", c.want)
			}
			if got, ok := Find(root, testID); got != want || ok != (want != "") {
				t.Errorf("Find = %q, %v; want %q", got, ok, want)
			}
		})
	}
}

func TestFindWhatWasPublished(t *testing.T) {
	// the second id spells a word the name must break
	for _, id := range []string{testID, "ab_sample_z"} {
		root := t.TempDir()
		work, name := WorkDir(root, id), Name("sample", id)
		put(t, filepath.Join(work, "video.mp4"), "movie")
		if err := Assemble(context.Background(), nil, work, name, Meta{ID: id}, "en"); err != nil {
			t.Fatal(err)
		}
		published, err := Publish(work, root, name)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := Find(root, id); !ok || got != published {
			t.Errorf("Find(%q) = %q, %v; want %q", id, got, ok, published)
		}
	}
}

func TestKeep(t *testing.T) {
	strictUmask(t)
	root := t.TempDir()
	file := filepath.Join(root, "Weblink", ".incoming", "keep")
	if err := Keep(root); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, root, map[string]string{filepath.Join("Weblink", ".incoming", "keep"): ""})
	wantMode(t, file, 0o644)
	wantMode(t, filepath.Dir(file), 0o755)
	// what is there stays as it is
	put(t, file, "mine")
	if err := Keep(root); err != nil {
		t.Fatal(err)
	}
	CleanIncoming(root, nil)
	wantFiles(t, root, map[string]string{filepath.Join("Weblink", ".incoming", "keep"): "mine"})
	// the movies folder is never made: its disk may be away
	away := filepath.Join(t.TempDir(), "movies")
	if err := Keep(away); err == nil {
		t.Error("no error")
	}
	wantGone(t, away)
}

func TestCleanIncoming(t *testing.T) {
	root := t.TempDir()
	const kept, old, older = "aaaaaaaaaaa", "bbbbbbbbbbb", "c-_cccccccc"
	var survivors []string
	for _, dir := range []string{kept, "short", "twelve_chars", "has.a.dot.x", ".hidden-one"} {
		put(t, filepath.Join(root, "Weblink", ".incoming", dir, "video.mp4.part"), "x")
		survivors = append(survivors, filepath.Join(".incoming", dir, "video.mp4.part"))
	}
	for _, dir := range []string{old, older} {
		put(t, filepath.Join(root, "Weblink", ".incoming", dir, "out", "f"), "x")
	}
	// a published folder is not work
	put(t, filepath.Join(root, "Weblink", old, old+".mp4"), "x")
	survivors = append(survivors, filepath.Join(old, old+".mp4"))

	CleanIncoming(root, map[string]bool{kept: true, old: false})

	got := slices.Sorted(maps.Keys(files(t, filepath.Join(root, "Weblink"))))
	slices.Sort(survivors)
	if !slices.Equal(got, survivors) {
		t.Errorf("left %q, want %q", got, survivors)
	}
	wantGone(t, filepath.Join(root, "Weblink", ".incoming", old))
	wantGone(t, filepath.Join(root, "Weblink", ".incoming", older))
}

func TestNothingMakesRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "movies")
	CleanIncoming(root, nil)
	if got, ok := Find(root, testID); ok {
		t.Errorf("Find = %q", got)
	}
	wantGone(t, root)
}

// The .nfo is whole under its name or not there at all.
func TestWriteFileReplaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	put(t, path, "old and longer")
	before, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer before.Close()
	if err := writeFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, dir, map[string]string{"f": "new"})
	// the old file was not written over: another one took its name
	var b bytes.Buffer
	if _, err := b.ReadFrom(before); err != nil || b.String() != "old and longer" {
		t.Errorf("the old file reads %q, %v", b.String(), err)
	}
}
