package queue

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/library"
)

const (
	// diskFile, in the queue's folder, holds the id of the movies disk, which
	// library.DiskMark holds on the disk itself: made when the first video is
	// published. Whoever replaces the disk removes diskFile.
	diskFile = "disk-id"
	// markMode: the mark is as readable as the library's other files.
	markMode = 0o644
)

// moviesRoot is the movies folder, one checkDisk allows to write into.
func (q *Queue) moviesRoot(ctx context.Context) (string, error) {
	info, err := q.d.Core.Info(ctx)
	if err != nil {
		return "", fmt.Errorf("movies folder: %w", err)
	}
	root := info.LibraryRoots.Movies
	// a relative one would be taken against the working folder
	if !filepath.IsAbs(root) {
		return "", noFolder("", "no movies folder at %q", root)
	}
	if err := q.checkDisk(root); err != nil {
		return "", err
	}
	return filepath.Clean(root), nil
}

// checkDisk allows writing into the movies folder root. The folder has to be
// there, as the queue never makes it. And a disk that is not mounted leaves
// behind the folder it is mounted on, which is on the system disk and must not
// fill up: so once a video is published the folder holds the mark of that disk,
// and until then it holds something. A disk may leave at any time: this is asked
// again before the queue writes. On the marked disk it also makes again what
// keeps the mark's folder from the trash.
func (q *Queue) checkDisk(root string) error {
	st, err := os.Stat(root)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return noFolder("", "no movies folder at %q", root)
	case err != nil:
		return err
	case !st.IsDir():
		return noFolder("", "no movies folder at %q", root)
	}

	file := filepath.Join(q.dir, diskFile)
	id, err := readID(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		entries, err := os.ReadDir(root)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return noFolder(downloader.ReasonEmptyFolder, "the movies folder %q is empty: is its disk mounted?", root)
		}
		return nil
	case err != nil:
		return err
	case id == "":
		return fmt.Errorf("%s names no disk (remove it to forget the disk)", file)
	}
	mark := library.DiskMark(root)
	switch found, err := readID(mark); {
	// ENOTDIR: something else stands where the addon's folder was
	case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
		return err
	case found != id:
		return noFolder(downloader.ReasonOtherDisk, "%s does not hold the id of the disk videos went to: "+
			"is the disk mounted? To accept the folder as it is remove %s", mark, file)
	}
	keepFolder(root)
	return nil
}

// keepFolder is library.Keep: a video goes into the library without it as well.
func keepFolder(root string) {
	if err := library.Keep(root); err != nil {
		log.Printf("weblink: the addon's folder: %v", err)
	}
}

// rememberDisk marks the disk a video was published on and remembers the mark,
// unless a disk is remembered already.
func (q *Queue) rememberDisk(root string) {
	file := filepath.Join(q.dir, diskFile)
	if _, err := os.Lstat(file); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	id := []byte(rand.Text() + "\n")
	mark := library.DiskMark(root)
	// the mark first: an id remembered without one would refuse the disk
	err := writeWhole(mark, id)
	if err == nil {
		// the mode is a nicety some file systems refuse
		_ = os.Chmod(mark, markMode)
		keepFolder(root)
		err = writeWhole(file, id)
	}
	if err != nil {
		log.Printf("weblink: movies disk: %v", err)
	}
}

// readID is the id the file at path holds, "" for an empty one.
func readID(path string) (string, error) {
	b, err := os.ReadFile(path)
	return strings.TrimSpace(string(b)), err
}

// noFolder is why the movies folder cannot be used.
func noFolder(reason downloader.Reason, format string, args ...any) error {
	return &downloader.Error{Code: downloader.CodeNoFolder, Reason: reason, Line: fmt.Sprintf(format, args...)}
}
