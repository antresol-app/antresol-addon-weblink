package library

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// reserve is what a download leaves free on the disk at the least.
const reserve = 2 << 30

// FreeBytes is the space free for the addon on the disk that holds path.
func FreeBytes(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, &os.PathError{Op: "statfs", Path: path, Err: err}
	}
	// the fields' types differ between systems
	return int64(st.Bavail) * int64(st.Bsize), nil
}

// DirSize is the size of the files in path, at any depth; what cannot be read,
// a path that is not there too, counts as nothing.
func DirSize(path string) int64 {
	var total int64
	filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// Enough reports whether free bytes are room for a video of size bytes, have of
// which are on the disk already: twice the size, for the parts and the video
// joined of them, and the reserve.
func Enough(free, size, have int64) bool {
	return free >= max(2*size-have, 0)+reserve
}
