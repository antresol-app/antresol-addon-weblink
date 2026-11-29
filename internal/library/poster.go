package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"io/fs"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	posterFile = "poster.jpg"
	fanartFile = "fanart.jpg"
	// pictureTimeout bounds the making of one picture.
	pictureTimeout = 60 * time.Second
	// posterFilter fills a 2:3 frame with a blurred copy of the picture and
	// lays the whole picture over it.
	posterFilter = "split=2[b][f];" +
		"[b]scale=1000:1500:force_original_aspect_ratio=increase,crop=1000:1500,gblur=sigma=40[bg];" +
		"[f]scale=1000:1500:force_original_aspect_ratio=decrease[fg];" +
		"[bg][fg]overlay=(W-w)/2:(H-h)/2"
	// barsCrop cuts a 4:3 picture to 16:9 about its middle, to the row: the bars
	// of a 480x360 one are 45 rows each, which ffmpeg would round without
	// «exact», leaving a black line.
	barsCrop = "crop=iw:trunc(iw*9/32)*2:exact=1"
)

// FFmpeg is the command that runs ffmpeg with these arguments, as whoever has
// ffmpeg wants it run; nil: there is no ffmpeg.
type FFmpeg func(ctx context.Context, args ...string) *exec.Cmd

// pictures puts into work/out what the video's thumbnail gives: fanart.jpg, the
// thumbnail, and poster.jpg, made of it by ffmpeg, both without the black bars
// a thumbnail of the video m may have. A picture that cannot be made is left
// out; bars that cannot be cut off stay.
func pictures(ctx context.Context, ffmpeg FFmpeg, work string, m Meta) {
	thumb, err := os.ReadFile(filepath.Join(work, thumbFile))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	cut := ""
	if ffmpeg != nil && barred(thumb, m.Width, m.Height) {
		cut = barsCrop
	}
	if err == nil {
		err = fanart(ctx, ffmpeg, work, cut, thumb)
	}
	if err != nil {
		log.Printf("weblink: fanart: %v", err)
	}
	if ffmpeg == nil {
		return
	}
	if err := poster(ctx, ffmpeg, work, cut); err != nil && ctx.Err() == nil {
		log.Printf("weblink: poster: %v", err)
	}
}

// barred reports a thumbnail with black bars above and below the picture: a 4:3
// one of a video wider than 3:2.
func barred(thumb []byte, width, height int) bool {
	if height <= 0 || 2*width <= 3*height {
		return false
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(thumb))
	return err == nil && size.Height > 0 && math.Abs(float64(size.Width)/float64(size.Height)-4.0/3) < 0.02
}

// fanart makes work/out/fanart.jpg: thumb as it is, or, with a filter cut, what
// is left of it.
func fanart(ctx context.Context, ffmpeg FFmpeg, work, cut string, thumb []byte) error {
	if cut != "" {
		err := render(ctx, ffmpeg, work, fanartFile, "-vf", cut, "-frames:v", "1", "-q:v", "2")
		if err == nil || ctx.Err() != nil {
			return nil
		}
		log.Printf("weblink: fanart keeps its bars: %v", err)
	}
	return writeFile(filepath.Join(work, outDir, fanartFile), thumb)
}

// poster makes work/out/poster.jpg of work/thumb.jpg, through the filter cut
// first when there is one. When it fails there is no poster.jpg.
func poster(ctx context.Context, ffmpeg FFmpeg, work, cut string) error {
	filter := "[0:v]"
	if cut != "" {
		filter += cut + ","
	}
	return render(ctx, ffmpeg, work, posterFile, "-filter_complex", filter+posterFilter, "-frames:v", "1", "-q:v", "3")
}

// render makes the picture file in work/out of work/thumb.jpg, as the output
// arguments say. When it fails there is no such file.
func render(ctx context.Context, ffmpeg FFmpeg, work, file string, output ...string) error {
	ctx, cancel := context.WithTimeout(ctx, pictureTimeout)
	defer cancel()
	// names relative to the working folder: ffmpeg would read a % or a : in a
	// folder's path its own way
	dst := filepath.Join(outDir, file)
	args := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", thumbFile}, output...)
	cmd := ffmpeg(ctx, append(args, dst)...)
	cmd.Dir = work
	// a child left holding the output must not hold up the library
	cmd.WaitDelay = 5 * time.Second
	said, err := cmd.CombinedOutput()
	made := filepath.Join(work, dst)
	if err == nil {
		if info, statErr := os.Stat(made); statErr != nil || info.Size() == 0 {
			err = errors.New("ffmpeg made no picture")
		}
	}
	if err != nil {
		os.Remove(made)
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(said))
	}
	// the mode is a nicety some file systems refuse
	_ = os.Chmod(made, fileMode)
	return nil
}
