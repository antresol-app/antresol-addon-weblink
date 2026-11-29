package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnough(t *testing.T) {
	const gib = int64(1) << 30
	for _, c := range []struct {
		size, have, need int64
	}{
		{0, 0, 2 * gib},
		{gib, 0, 4 * gib},
		{gib, gib / 2, 4*gib - gib/2},
		{gib, 2 * gib, 2 * gib},
		{gib, 3 * gib, 2 * gib},
		{0, gib, 2 * gib},
	} {
		if !Enough(c.need, c.size, c.have) {
			t.Errorf("Enough(%d, %d, %d) = false", c.need, c.size, c.have)
		}
		if Enough(c.need-1, c.size, c.have) {
			t.Errorf("Enough(%d, %d, %d) = true", c.need-1, c.size, c.have)
		}
	}
}

func TestFreeBytes(t *testing.T) {
	dir := t.TempDir()
	if free, err := FreeBytes(dir); err != nil || free <= 0 {
		t.Errorf("FreeBytes = %d, %v", free, err)
	}
	if free, err := FreeBytes(filepath.Join(dir, "missing")); err == nil {
		t.Errorf("FreeBytes of nothing = %d", free)
	}
}

func TestDirSize(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "big")
	put(t, outside, "0123456789")
	put(t, filepath.Join(dir, "a"), "123")
	put(t, filepath.Join(dir, "out", "deep", "b"), "4567")
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if got := DirSize(dir); got != 7 {
		t.Errorf("DirSize = %d, want 7", got)
	}
	if got := DirSize(filepath.Join(dir, "missing")); got != 0 {
		t.Errorf("DirSize of nothing = %d", got)
	}
}
