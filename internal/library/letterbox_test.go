package library

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// thumbnail is a w×h JPEG: red, with black rows of bar pixels above and below.
func thumbnail(t *testing.T, w, h, bar int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.Black, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, bar, w, h-bar), image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// pictured assembles a video of m with this thumbnail and returns the folder.
func pictured(t *testing.T, ffmpeg FFmpeg, thumb string, m Meta) (out, work string) {
	t.Helper()
	work = t.TempDir()
	put(t, filepath.Join(work, "video.mp4"), "movie")
	put(t, filepath.Join(work, "thumb.jpg"), thumb)
	if err := Assemble(context.Background(), ffmpeg, work, testName, m, "en"); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(work, "out"), work
}

// the thumbnails and videos, and whether the thumbnail's bars are cut off
func letterboxCases(t *testing.T) map[string]struct {
	thumb         string
	width, height int
	cut           bool
} {
	padded := thumbnail(t, 480, 360, 45)
	type c = struct {
		thumb         string
		width, height int
		cut           bool
	}
	return map[string]c{
		"a wide video":          {padded, 1920, 818, true},
		"a 16:9 video":          {padded, 1920, 1080, true},
		"a larger 4:3 picture":  {thumbnail(t, 640, 480, 60), 1280, 720, true},
		"a 4:3 video":           {padded, 480, 360, false},
		"a 3:2 video":           {padded, 720, 480, false},
		"a vertical video":      {padded, 1080, 1920, false},
		"a square video":        {padded, 1080, 1080, false},
		"a size nobody knows":   {padded, 0, 0, false},
		"a 16:9 thumbnail":      {thumbnail(t, 1280, 720, 0), 1920, 818, false},
		"a vertical thumbnail":  {thumbnail(t, 720, 1280, 0), 1920, 818, false},
		"no picture to measure": {"thumb", 1920, 818, false},
	}
}

// Which commands cut, whether or not there is an ffmpeg to run them.
func TestLetterboxCommands(t *testing.T) {
	for name, c := range letterboxCases(t) {
		t.Run(name, func(t *testing.T) {
			ffmpeg := plain(fakeFFmpeg(t, `echo "$*" >>args; printf made >"$dst"`))
			out, work := pictured(t, ffmpeg, c.thumb, Meta{ID: testID, Width: c.width, Height: c.height})
			b, err := os.ReadFile(filepath.Join(work, "args"))
			if err != nil {
				t.Fatal(err)
			}
			commands := strings.Split(strings.TrimSpace(string(b)), "\n")
			want := 1 // the poster
			fanart := c.thumb
			if c.cut {
				want, fanart = 2, "made"
			}
			if len(commands) != want {
				t.Fatalf("commands %q", commands)
			}
			for _, command := range commands {
				if strings.Contains(command, "crop=iw:trunc(iw*9/32)*2") != c.cut {
					t.Errorf("cut %v: %s", c.cut, command)
				}
			}
			if got := files(t, out)["fanart.jpg"]; got != fanart {
				t.Errorf("fanart.jpg holds %d bytes, want %d", len(got), len(fanart))
			}
		})
	}
}

// Without a working ffmpeg the thumbnail stays as it is.
func TestLetterboxKeptWithoutFFmpeg(t *testing.T) {
	thumb := thumbnail(t, 480, 360, 45)
	wide := Meta{ID: testID, Width: 1920, Height: 818}
	for name, ffmpeg := range map[string]FFmpeg{
		"none":    nil,
		"failing": plain(fakeFFmpeg(t, `printf half >"$dst"; exit 1`)),
	} {
		t.Run(name, func(t *testing.T) {
			captureLog(t)
			out, _ := pictured(t, ffmpeg, thumb, wide)
			got := files(t, out)
			if got["fanart.jpg"] != thumb {
				t.Errorf("fanart.jpg holds %d bytes, want the thumbnail's %d", len(got["fanart.jpg"]), len(thumb))
			}
			if _, ok := got["poster.jpg"]; ok {
				t.Error("a poster")
			}
		})
	}
}

// decoded is the picture at path.
func decoded(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func red(img image.Image, x, y int) bool {
	r, g, b, _ := img.At(x, y).RGBA()
	return r>>8 > 180 && g>>8 < 70 && b>>8 < 70
}

func TestLetterboxCut(t *testing.T) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	for name, c := range map[string]struct {
		width, height int
		fanart        image.Point
		cut           bool
	}{
		"a wide video":     {1920, 818, image.Pt(480, 270), true},
		"a 4:3 video":      {480, 360, image.Pt(480, 360), false},
		"a vertical video": {1080, 1920, image.Pt(480, 360), false},
	} {
		t.Run(name, func(t *testing.T) {
			out, _ := pictured(t, plain(path), thumbnail(t, 480, 360, 45), Meta{ID: testID, Width: c.width, Height: c.height})
			fanart := decoded(t, filepath.Join(out, "fanart.jpg"))
			if got := fanart.Bounds().Size(); got != c.fanart {
				t.Fatalf("fanart.jpg is %v, want %v", got, c.fanart)
			}
			// the first and the last row: of the picture, or of a bar. The row at
			// an edge shares its colour with the bar's, so it is only mostly red;
			// a row left of a bar is darker still.
			for _, y := range []int{0, c.fanart.Y - 1} {
				if r, _, _, _ := fanart.At(240, y).RGBA(); (r>>8 > 130) != c.cut {
					t.Errorf("fanart.jpg, row %d: red %d", y, r>>8)
				}
			}
			poster := decoded(t, filepath.Join(out, "poster.jpg"))
			if got := poster.Bounds().Size(); got != image.Pt(1000, 1500) {
				t.Fatalf("poster.jpg is %v", got)
			}
			// where the bars of the whole thumbnail land, above and below
			for _, y := range []int{420, 1080} {
				if red(poster, 500, y) != c.cut {
					t.Errorf("poster.jpg, row %d: red %v", y, !c.cut)
				}
			}
		})
	}
}
