package downloader

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testID = "dQw4w9WgXcQ"

// newTool is a Tool in folders of its own whose commands go to run.
func newTool(t *testing.T, run func(*exec.Cmd) error) *Tool {
	t.Helper()
	dir := t.TempDir()
	ffmpeg := executable(t, filepath.Join(dir, "ffmpeg"), "")
	return &Tool{
		Bundled:  executable(t, filepath.Join(dir, "yt-dlp"), ""),
		ToolsDir: filepath.Join(dir, "tools"),
		Deno:     filepath.Join(dir, "deno"),
		CacheDir: filepath.Join(dir, "cache"),
		TmpDir:   filepath.Join(dir, "tmp"),
		FFmpeg:   func() string { return ffmpeg },
		Run:      run,
	}
}

// executable writes a shell script of body at path.
func executable(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func common(tool *Tool) []string {
	return []string{
		"--ignore-config", "--no-plugin-dirs", "--no-playlist", "--use-extractors", "youtube",
		"--no-js-runtimes", "--js-runtimes", "deno:" + tool.Deno, "--no-remote-components",
		"--cache-dir", tool.CacheDir + "/yt-dlp", "--encoding", "utf-8", "--color", "never",
		"--socket-timeout", "30",
	}
}

func checkArgs(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("args\n  %q\nwant\n  %q", got, want)
	}
}

func TestInfoArgs(t *testing.T) {
	tool := newTool(t, nil)
	checkArgs(t, tool.InfoArgs(testID), append(common(tool),
		"--dump-single-json", "--", "https://www.youtube.com/watch?v="+testID))
}

// downloadArgs is what follows the common part and --ffmpeg-location.
func downloadArgs(id, selector string) []string {
	return []string{
		"--retries", "10", "--fragment-retries", "10", "--continue", "--part", "--no-mtime",
		"--format", selector, "--format-sort", "lang,quality,res,fps,proto", "--merge-output-format", "mp4", "--remux-video", "mp4",
		"--write-thumbnail", "--convert-thumbnails", "jpg",
		"--output", "video.%(ext)s", "--output", "thumbnail:thumb.%(ext)s",
		"--newline", "--progress", "--progress-delta", "1",
		"--progress-template", "download:wl-dl %(progress.downloaded_bytes)s %(progress.total_bytes)s %(progress.total_bytes_estimate)s %(info.format_id)s",
		"--", "https://www.youtube.com/watch?v=" + id,
	}
}

func TestDownloadArgs(t *testing.T) {
	tool := newTool(t, nil)
	const selector = "bv[width=1920][height=1080]+ba/b[width=1920][height=1080]"
	want := append(common(tool), "--ffmpeg-location", tool.FFmpeg())
	checkArgs(t, tool.DownloadArgs(testID, selector), append(want, downloadArgs(testID, selector)...))

	// no ffmpeg found: the tool looks for it itself
	missing := filepath.Join(t.TempDir(), "ffmpeg")
	tool.FFmpeg = func() string { return missing }
	checkArgs(t, tool.DownloadArgs(testID, selector), append(common(tool), downloadArgs(testID, selector)...))
}

func TestFFmpegPath(t *testing.T) {
	dir := t.TempDir()
	onPath := executable(t, filepath.Join(dir, "ffmpeg"), "")
	other := executable(t, filepath.Join(dir, "ffmpeg-core"), "")
	t.Setenv("PATH", dir)
	for name, c := range map[string]struct {
		ffmpeg func() string
		want   string
	}{
		"unset":     {nil, onPath},
		"empty":     {func() string { return "" }, onPath},
		"a path":    {func() string { return other }, other},
		"a name":    {func() string { return "ffmpeg-core" }, other},
		"not there": {func() string { return filepath.Join(dir, "no") }, ""},
	} {
		if got := (&Tool{FFmpeg: c.ffmpeg}).FFmpegPath(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if got := (&Tool{FFmpeg: c.ffmpeg}).FFmpegCommand(); (got == nil) != (c.want == "") {
			t.Errorf("%s: a command %v for %q", name, got != nil, c.want)
		}
	}
}

func TestDownloadRunsInDir(t *testing.T) {
	var ran *exec.Cmd
	tool := newTool(t, func(cmd *exec.Cmd) error { ran = cmd; return nil })
	dir := filepath.Join(t.TempDir(), "100% $HOME %(title)s")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := tool.Download(context.Background(), DownloadRequest{ID: testID, Selector: "b", Dir: dir}, nil); err != nil {
		t.Fatal(err)
	}
	if ran == nil || ran.Dir != dir {
		t.Fatalf("not run in %s: %+v", dir, ran)
	}
	for _, a := range ran.Args {
		if strings.Contains(a, dir) {
			t.Errorf("the folder is in an argument: %q", a)
		}
	}
	if !slices.Contains(ran.Args, tool.Bundled) {
		t.Errorf("not the bundled tool: %q", ran.Args)
	}

	// without a folder the files would land wherever the addon runs
	ran = nil
	if err := tool.Download(context.Background(), DownloadRequest{ID: testID, Selector: "b"}, nil); err == nil || ran != nil {
		t.Errorf("no folder: err %v, ran %v", err, ran != nil)
	}
}

func TestInfoRejectsBadID(t *testing.T) {
	tool := newTool(t, func(cmd *exec.Cmd) error {
		t.Errorf("a process was started: %q", cmd.Args)
		return nil
	})
	for _, id := range []string{"", "short", "--exec=rm x", "dQw4w9WgXcQ&x", "../../../etc", testID + "\n"} {
		if info, err := tool.Info(context.Background(), id); err == nil || info != nil || CodeOf(err) != CodeOther {
			t.Errorf("Info(%q) = %v, %v", id, info, err)
		}
		err := tool.Download(context.Background(), DownloadRequest{ID: id, Selector: "b", Dir: t.TempDir()}, nil)
		if err == nil || CodeOf(err) != CodeOther {
			t.Errorf("Download(%q) = %v", id, err)
		}
	}
}
