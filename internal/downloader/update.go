package downloader

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	updateEvery = 24 * time.Hour
	// updateLimit bounds the tool's self-update.
	updateLimit  = 2 * time.Minute
	versionLimit = 30 * time.Second
)

func (t *Tool) copyPath() string { return filepath.Join(t.ToolsDir, "yt-dlp") }

// Loop updates the tool at start and daily until ctx ends.
func (t *Tool) Loop(ctx context.Context) {
	tick := time.NewTicker(updateEvery)
	defer tick.Stop()
	for {
		t.Update(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Update refreshes the copy in ToolsDir (the site breaks old versions often):
// made from the bundled one when missing or older, then its own -U; commands use
// it while it answers --version, else the bundled one. The release pins and
// checks only the bundled binary: the copy is whatever the tool's own updater
// fetched, and runs with the addon's rights.
func (t *Tool) Update(ctx context.Context) {
	t.upd.Lock()
	defer t.upd.Unlock()
	cp := t.copyPath()
	if err := os.MkdirAll(t.ToolsDir, 0o755); err != nil {
		log.Printf("weblink: tools folder: %v", err)
		return
	}
	bundledV, copyV := t.version(ctx, t.Bundled), t.version(ctx, cp)
	if ctx.Err() != nil {
		return // stopped: an unanswered question says nothing about the copy
	}
	// versions are dates (2026.10.26): a later one sorts after
	if copyV == "" || (bundledV != "" && bundledV > copyV) {
		if err := copyFile(t.Bundled, cp); err != nil {
			log.Printf("weblink: copy the download tool: %v", err)
			t.cur.Store(t.Bundled)
			return
		}
	}
	limited, cancel := context.WithTimeout(ctx, updateLimit)
	defer cancel()
	out := &tail{n: 4 << 10}
	cmd := lowPriority(t.command(limited, cp, "--ignore-config", "--no-plugin-dirs", "-U"))
	cmd.Stdout, cmd.Stderr = out, out
	if err := t.run(cmd, nil); err != nil && ctx.Err() == nil {
		log.Printf("weblink: the download tool's update (-U): %v: %s", err, strings.TrimSpace(out.String()))
	}
	v := t.version(ctx, cp)
	switch {
	case v != "":
		t.cur.Store(cp)
	case ctx.Err() == nil:
		// a broken update: the bundled one now, a fresh copy next time
		os.Remove(cp)
		t.cur.Store(t.Bundled)
	}
}

// version is what tool --version prints ("" when it does not run).
func (t *Tool) version(ctx context.Context, tool string) string {
	if st, err := os.Stat(tool); err != nil || st.IsDir() {
		return ""
	}
	limited, cancel := context.WithTimeout(ctx, versionLimit)
	defer cancel()
	out := &head{n: 256}
	cmd := t.command(limited, tool, "--ignore-config", "--no-plugin-dirs", "--version")
	cmd.Stdout = out
	if err := t.run(cmd, nil); err != nil {
		return ""
	}
	return strings.TrimSpace(out.b.String())
}

// copyFile copies the executable from to to, through a temp name.
func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to + ".tmp"
	defer os.Remove(tmp) // gone already after the rename
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, to)
}
