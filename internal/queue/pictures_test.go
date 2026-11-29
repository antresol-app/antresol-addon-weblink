package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
)

// realPictures downloads as the fake does and makes pictures as the tool does.
type realPictures struct {
	*fakeTool
	real *downloader.Tool
}

func (r realPictures) FFmpegCommand() func(context.Context, ...string) *exec.Cmd {
	return r.real.FFmpegCommand()
}

// recordedPictures downloads as the fake does and notes what ffmpeg is asked.
type recordedPictures struct {
	*fakeTool
	asked *[]string
}

func (r recordedPictures) FFmpegCommand() func(context.Context, ...string) *exec.Cmd {
	return func(ctx context.Context, args ...string) *exec.Cmd {
		*r.asked = append(*r.asked, strings.Join(args, " "))
		return exec.CommandContext(ctx, "/bin/sh", "-c", `printf jpg >"$0"`, args[len(args)-1])
	}
}

// What the site tells of the video's picture decides whether the thumbnail has
// bars to cut off.
func TestPicturesOfAWideVideo(t *testing.T) {
	e := newEnv(t)
	var asked []string
	e.deps.Tool = recordedPictures{e.tool, &asked}
	e.videos.get = func(id string) (*video.Info, error) {
		in := info(id, 1080)
		return in, json.Unmarshal([]byte(`{"width":1920,"height":818}`), in)
	}
	var thumb bytes.Buffer
	if err := jpeg.Encode(&thumb, image.NewGray(image.Rect(0, 0, 480, 360)), nil); err != nil {
		t.Fatal(err)
	}
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		put(t, filepath.Join(r.Dir, "thumb.jpg"), thumb.String())
		return writeVideo(r)
	}
	q := e.open()
	e.add(q, id1)
	stop := e.run(q)
	await(t, q, id1, StateDone)
	stop()
	if len(asked) != 2 || !strings.Contains(asked[0], "crop=iw:") || !strings.Contains(asked[1], "crop=iw:") {
		t.Errorf("ffmpeg was asked %q", asked)
	}
}

// ffmpeg is code of the server's choosing that reads a file from the net: it
// gets what a download gets, none of the addon's secrets and no priority.
func TestPicturesRunAsDownloadsDo(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	seen, ffmpeg := filepath.Join(dir, "seen"), filepath.Join(dir, "ffmpeg")
	put(t, ffmpeg, "#!/bin/sh\n{ env; echo \"NICENESS=$(ps -o ni= -p $$ | tr -d ' ')\"; } >>'"+seen+"'\n"+
		"for dst; do :; done\nprintf jpg >\"$dst\"\n")
	if err := os.Chmod(ffmpeg, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := &downloader.Tool{
		FFmpeg: func() string { return ffmpeg },
		TmpDir: filepath.Join(dir, "tmp"), CacheDir: filepath.Join(dir, "cache"),
	}
	e.deps.Tool = realPictures{e.tool, tool}
	for _, name := range []string{"ANTRESOL_ADDON_TOKEN", "ANTRESOL_ADDON_USER_KEY"} {
		t.Setenv(name, "secret")
	}
	e.tool.download = func(_ context.Context, _ int, r downloader.DownloadRequest, _ func(downloader.Progress)) error {
		put(t, filepath.Join(r.Dir, "thumb.jpg"), "thumb")
		return writeVideo(r)
	}
	q := e.open()
	e.add(q, id1)
	e.run(q)
	await(t, q, id1, StateDone)

	wantContent(t, filepath.Join(filepath.Dir(e.published(id1)), "poster.jpg"), "jpg")
	b, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if strings.Contains(got, "ANTRESOL_ADDON") {
		t.Error("ffmpeg gets the addon's secrets")
	}
	if !strings.Contains(got, "TMPDIR="+tool.TmpDir+"\n") {
		t.Errorf("ffmpeg does not run in the tool's environment")
	}
	if _, err := exec.LookPath("nice"); err == nil {
		_, after, _ := strings.Cut(got, "NICENESS=")
		line, _, _ := strings.Cut(after, "\n")
		if n, err := strconv.Atoi(line); err != nil || n < 19 {
			t.Errorf("ffmpeg runs at niceness %q", line)
		}
	}
}
