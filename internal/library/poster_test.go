package library

import (
	"bytes"
	"context"
	"image/jpeg"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// captureLog keeps the log lines of a test out of its output.
func captureLog(t *testing.T) *bytes.Buffer {
	var b bytes.Buffer
	old := log.Writer()
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(old) })
	return &b
}

// fakeFFmpeg is a shell script in ffmpeg's place; $dst is its last argument.
func fakeFFmpeg(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\nfor dst; do :; done\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// plain runs the ffmpeg at path as it is ("": there is none).
func plain(path string) FFmpeg {
	if path == "" {
		return nil
	}
	return func(ctx context.Context, args ...string) *exec.Cmd { return exec.CommandContext(ctx, path, args...) }
}

func TestPoster(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	for _, size := range []string{"1280x720", "720x1280", "480x360"} {
		t.Run(size, func(t *testing.T) {
			// a folder ffmpeg would read as a pattern or a protocol
			work := filepath.Join(t.TempDir(), "file:100% %d")
			if err := os.MkdirAll(filepath.Join(work, "out"), 0o755); err != nil {
				t.Fatal(err)
			}
			draw := exec.Command(ffmpeg, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "color=c=red:s="+size,
				"-frames:v", "1", "thumb.jpg")
			draw.Dir = work
			if out, err := draw.CombinedOutput(); err != nil {
				t.Fatalf("thumbnail: %v: %s", err, out)
			}
			if err := poster(context.Background(), plain(ffmpeg), work, ""); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(filepath.Join(work, "out", "poster.jpg"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			img, err := jpeg.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			if b := img.Bounds(); b.Dx() != 1000 || b.Dy() != 1500 {
				t.Errorf("%dx%d, want 1000x1500", b.Dx(), b.Dy())
			}
		})
	}
}

func TestPosterCommand(t *testing.T) {
	work := t.TempDir()
	if err := os.Mkdir(filepath.Join(work, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	ffmpeg := fakeFFmpeg(t, `printf '%s\n' "$@" >args; printf jpg >"$dst"`)
	if err := poster(context.Background(), plain(ffmpeg), work, ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(work, "args"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", "thumb.jpg", "-filter_complex",
		"[0:v]split=2[b][f];[b]scale=1000:1500:force_original_aspect_ratio=increase,crop=1000:1500,gblur=sigma=40[bg];" +
			"[f]scale=1000:1500:force_original_aspect_ratio=decrease[fg];[bg][fg]overlay=(W-w)/2:(H-h)/2",
		"-frames:v", "1", "-q:v", "3", "out/poster.jpg"}
	if got := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"); !slices.Equal(got, want) {
		t.Errorf("arguments\n%q\nwant\n%q", got, want)
	}
}

func TestPosterFailureLeavesNothing(t *testing.T) {
	for name, body := range map[string]string{
		"fails half way":  `printf half >"$dst"; echo boom >&2; exit 1`,
		"writes nothing":  `exit 0`,
		"writes no bytes": `: >"$dst"`,
	} {
		t.Run(name, func(t *testing.T) {
			work := t.TempDir()
			if err := os.Mkdir(filepath.Join(work, "out"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := poster(context.Background(), plain(fakeFFmpeg(t, body)), work, ""); err == nil {
				t.Error("no error")
			}
			if _, err := os.Stat(filepath.Join(work, "out", "poster.jpg")); !os.IsNotExist(err) {
				t.Errorf("poster.jpg is there: %v", err)
			}
		})
	}
}
