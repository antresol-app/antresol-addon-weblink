package queue

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

const storeVersion = 1

// stored is queue.json.
type stored struct {
	Version int    `json:"version"`
	Jobs    []*Job `json:"jobs"`
}

// load reads the jobs of the file at path. A file that is not a queue is put
// aside as path.bad and holds none; one that cannot be read is an error.
func load(path string) ([]*Job, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s stored
	err = json.Unmarshal(b, &s)
	if err == nil && s.Version != storeVersion {
		err = fmt.Errorf("version %d", s.Version)
	}
	if err != nil {
		log.Printf("weblink: %s is not a queue (%v): starting an empty one", path, err)
		return nil, os.Rename(path, path+".bad")
	}
	return s.Jobs, nil
}

// store writes the jobs to the file at path.
func store(path string, jobs []*Job) error {
	if jobs == nil {
		jobs = []*Job{}
	}
	b, err := json.Marshal(stored{storeVersion, jobs})
	if err != nil {
		return err
	}
	return writeWhole(path, b)
}

// writeWhole writes b to the file at path: under the name there is the old
// content or the whole new one.
func writeWhole(path string, b []byte) error {
	// a name of its own: another instance may be writing too
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // there is none once renamed
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
