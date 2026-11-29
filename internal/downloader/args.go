package downloader

import (
	"path/filepath"

	"github.com/antresol-app/antresol-addon-weblink/internal/link"
)

// progressTemplate makes the tool print a progress line parseProgress reads.
const progressTemplate = "download:" + progressMark + " %(progress.downloaded_bytes)s %(progress.total_bytes)s" +
	" %(progress.total_bytes_estimate)s %(info.format_id)s"

// commonArgs start every command about a video: no settings or plugins of the
// machine, no other site, and no JavaScript but the pinned Deno's with the
// scripts the tool brings itself.
func (t *Tool) commonArgs() []string {
	return []string{
		"--ignore-config", "--no-plugin-dirs", "--no-playlist", "--use-extractors", "youtube",
		"--no-js-runtimes", "--js-runtimes", "deno:" + t.Deno, "--no-remote-components",
		"--cache-dir", filepath.Join(t.CacheDir, "yt-dlp"), "--encoding", "utf-8", "--color", "never",
		"--socket-timeout", "30",
	}
}

// InfoArgs ask about the video with a valid id (link.ValidID).
func (t *Tool) InfoArgs(id string) []string {
	return append(t.commonArgs(), "--dump-single-json", "--", link.WatchURL(id))
}

// DownloadArgs download what selector picks of the video with a valid id into
// the working folder: video.mp4 and thumb.jpg.
func (t *Tool) DownloadArgs(id, selector string) []string {
	args := t.commonArgs()
	if ffmpeg := t.FFmpegPath(); ffmpeg != "" {
		args = append(args, "--ffmpeg-location", ffmpeg)
	}
	return append(args,
		"--retries", "10", "--fragment-retries", "10", "--continue", "--part", "--no-mtime",
		// of the formats the selector leaves: the preferred language (the
		// original track, where the selector names none), the better quality,
		// the larger picture, the higher frame rate, and only then https before
		// m3u8. These sort fields outrank all the tool would sort by itself, so
		// proto alone would take a worse format for its address.
		"--format", selector, "--format-sort", "lang,quality,res,fps,proto",
		"--merge-output-format", "mp4", "--remux-video", "mp4",
		"--write-thumbnail", "--convert-thumbnails", "jpg",
		// names relative to the working folder: a folder's path would be read
		// as part of the template
		"--output", "video.%(ext)s", "--output", "thumbnail:thumb.%(ext)s",
		"--newline", "--progress", "--progress-delta", "1",
		"--progress-template", progressTemplate,
		"--", link.WatchURL(id))
}
