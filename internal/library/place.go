package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/antresol-app/antresol-addon-weblink/internal/link"
)

const (
	// folder is the addon's folder in the movies folder.
	folder = "Weblink"
	// incoming holds the work folders; the dot hides it from the scanner.
	incoming = ".incoming"
	// videoFile and thumbFile are what a download leaves in its work folder.
	videoFile = "video.mp4"
	thumbFile = "thumb.jpg"
	// outDir, in a work folder, is where the video's folder is put together.
	outDir = "out"

	dirMode  = 0o755
	fileMode = 0o644
)

// rename moves what Publish puts into the library (tests watch it).
var rename = os.Rename

// WorkDir is where the video with this id is downloaded and put together.
func WorkDir(root, id string) string {
	return filepath.Join(root, folder, incoming, id)
}

// DiskMark is the file, in the addon's folder of the movies folder root, that
// tells the disk the videos are on from any other; the dot hides it from the
// scanner.
func DiskMark(root string) string { return filepath.Join(root, folder, ".disk-id") }

// Keep makes the empty file Weblink/.incoming/keep in the movies folder root,
// which it never makes, unless something is there under that name. Deleting the
// only video of the addon's folder, the server would move the whole folder to
// the trash, the disk's mark with it, if all else in it were hidden files; a
// file with a visible name, even in a hidden folder, keeps it in place.
func Keep(root string) error {
	dir := filepath.Join(root, folder)
	for _, d := range []string{dir, filepath.Join(dir, incoming)} {
		if err := mkdir(d); err != nil {
			return err
		}
	}
	file := filepath.Join(dir, incoming, "keep")
	if _, err := os.Lstat(file); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return writeFile(file, nil)
}

// MakeWorkDir makes the work folder of the video with this id in the movies
// folder root, which it never makes: when its disk is away the video would land
// elsewhere.
func MakeWorkDir(root, id string) error {
	// WorkDir of anything else is another folder
	if !link.ValidID(id) {
		return fmt.Errorf("%q is not a video id", id)
	}
	// one folder at a time: each needs the one it is in
	for _, dir := range []string{filepath.Join(root, folder), filepath.Join(root, folder, incoming), WorkDir(root, id)} {
		if err := mkdir(dir); err != nil {
			return err
		}
	}
	return nil
}

// Downloaded reports whether the work folder holds a video, as downloaded or as
// Assemble put it together. That it is whole only the one who downloaded it
// knows.
func Downloaded(work string) bool {
	_, err := downloaded(work)
	return err == nil
}

// DropDownloaded removes the video the work folder holds, so that the next
// download makes it anew; partial files stay.
func DropDownloaded(work string) error {
	return errors.Join(os.RemoveAll(filepath.Join(work, videoFile)), os.RemoveAll(filepath.Join(work, outDir)))
}

// Find is the video with this id already in the movies folder root, in a folder
// of its own whatever title it was named after.
func Find(root, id string) (video string, ok bool) {
	parent := filepath.Join(root, folder)
	// not filepath.Glob: the brackets of the names would be a pattern
	entries, err := os.ReadDir(parent)
	if err != nil {
		return "", false
	}
	tag := idTag(id)
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, tag) {
			continue
		}
		if video, ok := videoIn(filepath.Join(parent, name), name); ok {
			return video, true
		}
	}
	return "", false
}

// videoExts are what the video of a folder ends in: the mp4 that was put
// there, or the mkv the server may have made of it since.
var videoExts = []string{".mp4", ".mkv"}

// videoIn is the video of the folder dir named name.
func videoIn(dir, name string) (string, bool) {
	for _, ext := range videoExts {
		if path := filepath.Join(dir, name+ext); isFile(path) {
			return path, true
		}
	}
	return "", false
}

// Assemble puts the folder of the video name together in work/out from what the
// download left in work: the video, its .nfo and, where the thumbnail and
// ffmpeg (nil: none) allow, its pictures. It may be called again after being
// stopped. The error is ctx's own when ctx ended.
func Assemble(ctx context.Context, ffmpeg FFmpeg, work, name string, m Meta, lang string) error {
	video, err := downloaded(work)
	if err != nil {
		return err
	}
	out := filepath.Join(work, outDir)
	if err := mkdir(out); err != nil {
		return err
	}
	// what an earlier try left, under an older title perhaps, is not published
	if err := empty(out, video); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(out, name+".nfo"), NFO(m, lang)); err != nil {
		return err
	}
	pictures(ctx, ffmpeg, work, m)
	if err := ctx.Err(); err != nil {
		return err
	}
	final := filepath.Join(out, name+".mp4")
	if err := os.Rename(video, final); err != nil {
		return err
	}
	// the mode is a nicety some file systems refuse
	_ = os.Chmod(final, fileMode)
	return nil
}

// downloaded is the video to put together: the one the download left, else the
// one an earlier try has already moved into out.
func downloaded(work string) (string, error) {
	if path := filepath.Join(work, videoFile); isFile(path) {
		return path, nil
	}
	out := filepath.Join(work, outDir)
	entries, err := os.ReadDir(out)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	for _, e := range entries {
		if e.Type().IsRegular() && filepath.Ext(e.Name()) == ".mp4" {
			return filepath.Join(out, e.Name()), nil
		}
	}
	return "", fmt.Errorf("no downloaded video in %s", work)
}

// Publish moves the folder Assemble put together in work into the movies folder
// root, removes work and returns the video in the library. A video that is there
// under this name already is kept as it is, and whatever else stands under a
// video's name, a link to nowhere too, stops the move. The scanner may look at
// any moment: it never sees a video without its .nfo.
func Publish(work, root, name string) (video string, err error) {
	// root is never made: when its disk is away the video would land elsewhere
	if info, err := os.Stat(root); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", root)
	}
	parent := filepath.Join(root, folder)
	if err := mkdir(parent); err != nil {
		return "", err
	}
	target := filepath.Join(parent, name)
	video, ok := videoIn(target, name)
	if !ok {
		if err := free(target, name); err != nil {
			return "", err
		}
		if err := move(filepath.Join(work, outDir), target, name); err != nil {
			return "", err
		}
		video = filepath.Join(target, name+".mp4")
	}
	// the video is in the library, whatever happens to the work folder
	if err := os.RemoveAll(work); err != nil {
		log.Printf("weblink: work folder: %v", err)
	}
	return video, nil
}

// free reports that nothing at all stands under the names of the video in the
// folder target. What cannot be looked at, or is a link that leads nowhere now,
// is the user's file as well: a move would replace it.
func free(target, name string) error {
	for _, ext := range videoExts {
		path := filepath.Join(target, name+ext)
		_, err := os.Lstat(path)
		switch {
		case err == nil:
			return fmt.Errorf("not replacing %s: %w", path, fs.ErrExist)
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
	}
	return nil
}

// move makes target, which holds no video, the video's folder, with the files
// of out.
func move(out, target, name string) error {
	video, nfo := name+".mp4", name+".nfo"
	if !isFile(filepath.Join(out, video)) {
		return fmt.Errorf("no video to publish in %s", out)
	}
	// an earlier try may have moved the .nfo already
	if !isFile(filepath.Join(out, nfo)) && !isFile(filepath.Join(target, nfo)) {
		return fmt.Errorf("no .nfo to publish in %s", out)
	}
	_, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return rename(out, target) // all of it appears at once
	}
	if err != nil {
		return err
	}
	// a folder left behind takes the files one by one, the video last
	for _, file := range []string{nfo, posterFile, fanartFile, video} {
		from := filepath.Join(out, file)
		if file != video {
			if _, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) {
				continue
			}
		}
		if err := rename(from, filepath.Join(target, file)); err != nil {
			return err
		}
	}
	return nil
}

// CleanIncoming removes the work folders in the movies folder root of the
// videos that are not in keep. Anything not named by a video id stays.
func CleanIncoming(root string, keep map[string]bool) {
	dir := filepath.Join(root, folder, incoming)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("weblink: work folders: %v", err)
	}
	for _, e := range entries {
		if id := e.Name(); link.ValidID(id) && !keep[id] {
			if err := os.RemoveAll(filepath.Join(dir, id)); err != nil {
				log.Printf("weblink: work folder: %v", err)
			}
		}
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// mkdir makes dir, whose parent is there, readable by all whatever the umask.
func mkdir(dir string) error {
	err := os.Mkdir(dir, dirMode)
	if errors.Is(err, fs.ErrExist) {
		if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
			return nil
		}
	}
	if err != nil {
		return err
	}
	// the mode is a nicety some file systems refuse
	_ = os.Chmod(dir, dirMode)
	return nil
}

// empty removes what the folder dir holds, but for keep.
func empty(dir, keep string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if path := filepath.Join(dir, e.Name()); path != keep {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeFile writes data beside path, onto the disk, and renames it there: under
// the name there is the old file or the whole new one.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // there is none once renamed
	_, err = f.Write(data)
	// the mode is a nicety some file systems refuse
	_ = f.Chmod(fileMode)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
