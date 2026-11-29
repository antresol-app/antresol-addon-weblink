package downloader

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestClassify(t *testing.T) {
	const at = "ERROR: [site] dQw4w9WgXcQ: "
	cases := map[Code][]string{
		CodeNoSpace: {
			"ERROR: unable to write data: [Errno 28] No space left on device",
			"ERROR: No space left on device",
			"ERROR: unable to write data: errno 28",
			"ERROR: [Errno 122] Disk quota exceeded",
			"OSError: [Errno 28] No space left on device", // no ERROR: line
		},
		CodeNoPermission: {
			"ERROR: unable to open for writing: [Errno 13] Permission denied: 'video.mp4.part'",
			"ERROR: Permission denied",
			"ERROR: Errno 13",
			"ERROR: unable to create directory: [Errno 30] Read-only file system",
			"ERROR: read-only file system",
			"ERROR: Errno 30",
		},
		CodeFormat: {
			at + "Requested format is not available. Use --list-formats for a list of available formats",
		},
		CodeBotCheck: {
			at + "Sign in to confirm you’re not a bot. Use --cookies-from-browser or --cookies for the authentication.",
			at + "Sign in to confirm you're not a bot",
			at + "Video unavailable. This content isn't available, try again later",
			at + "Video unavailable. This content isn’t available, try again later",
			at + "Your account has been rate-limited by YouTube for up to an hour",
			at + "Please solve the CAPTCHA",
			"ERROR: unable to download video data: HTTP Error 429: Too Many Requests",
		},
		CodeSignIn: {
			at + "Sign in to confirm your age. This video may be inappropriate for some users.",
			at + "This video is age-restricted",
			at + "Private video. Sign in if you've been granted access",
			at + "This video is private",
			at + "This video is available to this channel's members on level: x",
			at + "Join this channel to get access to members-only content like this video",
			at + "members-only content",
			at + "Join this channel",
			at + "This video requires payment to watch",
			at + "Please sign in",
			at + "This video is only available for registered users",
		},
		CodeLive: {
			at + "This live event will begin in 3 hours.",
			at + "Premieres in 5 minutes",
			at + "Premiere will begin shortly",
		},
		CodeUnavailable: {
			at + "Video unavailable",
			at + "This video has been removed by the uploader",
			at + "This video is no longer available because the account was closed",
			at + "This video is not available in your country",
			at + "This account has been terminated",
			at + "This video does not exist",
			at + "The uploader has set a geo restriction",
			at + "This video is unavailable",
			at + "This video isn't available anymore",
			at + "This video isn’t available anymore",
			"WARNING: [site] please sign in\n" + at + "Video unavailable\n",
		},
		CodeOther: {
			"",
			at + "Unable to extract player response",
			"ERROR: ffmpeg exited with code 1",
			"WARNING: sign in\nERROR: something else",
			"ERROR: [Errno 3] No such process",
		},
	}
	for want, outputs := range cases {
		for _, output := range outputs {
			if got := Classify(output).Code; got != want {
				t.Errorf("Classify(%q) = %s, want %s", output, got, want)
			}
		}
	}
	// the first rule that matches any ERROR: line
	two := "ERROR: Video unavailable\nERROR: [Errno 28] No space left on device\nERROR: Premieres in 1 day\n"
	if got := Classify(two).Code; got != CodeNoSpace {
		t.Errorf("rules in order: %s", got)
	}
}

func TestClassifyLine(t *testing.T) {
	for output, want := range map[string]string{
		"":                       "",
		"\n \n":                  "",
		"boom\n  last words  \n": "last words",
		"ERROR: first\r\nWARNING: x\r\n  ERROR: second\r\nTraceback\r\n": "ERROR: second",
	} {
		if got := Classify(output).Line; got != want {
			t.Errorf("Classify(%q).Line = %q, want %q", output, got, want)
		}
	}
}

func TestCodeOf(t *testing.T) {
	err := &Error{Code: CodeLive, Line: "ERROR: soon"}
	if got := err.Error(); got != "download tool: live: ERROR: soon" {
		t.Errorf("Error() = %q", got)
	}
	for want, err := range map[Code]error{
		CodeLive:  fmt.Errorf("download: %w", err),
		CodeOther: errors.New("x"),
	} {
		if got := CodeOf(err); got != want {
			t.Errorf("CodeOf(%v) = %s, want %s", err, got, want)
		}
	}
	if got := CodeOf(context.Canceled); got != CodeOther {
		t.Errorf("CodeOf(canceled) = %s", got)
	}
}
