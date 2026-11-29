package downloader

import (
	"errors"
	"strings"
)

// Code names why a video cannot be had.
type Code string

const (
	CodeUnavailable  Code = "unavailable" // not there, removed or blocked
	CodeSignIn       Code = "sign_in"     // wants a signed-in viewer
	CodeBotCheck     Code = "bot_check"   // the site refuses this server for now
	CodeLive         Code = "live"        // running or coming live
	CodeNoSpace      Code = "no_space"
	CodeNoPermission Code = "no_permission"
	CodeNoFolder     Code = "no_folder"
	CodeStalled      Code = "stalled" // no progress for too long
	CodeFormat       Code = "format"  // the chosen quality is not offered any more
	CodeOther        Code = "other"
)

// Reason narrows a code down where the code's own text would not say enough.
type Reason string

const (
	ReasonEmptyFolder Reason = "empty"      // no_folder: nothing at all in the movies folder
	ReasonOtherDisk   Reason = "other_disk" // no_folder: without the mark of the disk videos went to
)

// Error is a failure of the tool: its code and the line that tells of it.
type Error struct {
	Code   Code
	Reason Reason // "": the code says it all
	Line   string
}

func (e *Error) Error() string { return "download tool: " + string(e.Code) + ": " + e.Line }

// rules map what the tool says, in lower case, to a code; the first rule that
// matches wins.
var rules = []struct {
	code  Code
	marks []string
}{
	{CodeNoSpace, []string{"no space left on device", "errno 28", "disk quota exceeded"}},
	{CodeNoPermission, []string{"permission denied", "errno 13", "read-only file system", "errno 30"}},
	{CodeFormat, []string{"requested format is not available"}},
	{CodeBotCheck, []string{"not a bot", "rate-limited by youtube", "this content isn't available, try again later", "captcha", "http error 429"}},
	{CodeSignIn, []string{"confirm your age", "age-restricted", "private video", "this video is private", "members-only",
		"channel's members", "join this channel", "requires payment", "sign in", "only available for registered users"}},
	{CodeLive, []string{"this live event will begin", "premieres in", "premiere will begin"}},
	{CodeUnavailable, []string{"video unavailable", "video is unavailable", "video isn't available", "has been removed",
		"no longer available", "not available", "has been terminated", "does not exist", "geo restriction"}},
}

// Classify reads why the tool failed from its error output: from the ERROR:
// lines, or from all of it when there is none. Line is the last ERROR: line,
// else the last line that says anything.
func Classify(output string) *Error {
	var reasons []string
	last := ""
	for line := range strings.Lines(output) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		last = line
		if strings.HasPrefix(line, "ERROR:") {
			reasons = append(reasons, line)
		}
	}
	text := output
	if len(reasons) > 0 {
		text, last = strings.Join(reasons, "\n"), reasons[len(reasons)-1]
	}
	// the site writes its apostrophes both ways
	text = strings.ToLower(strings.ReplaceAll(text, "’", "'"))
	for _, r := range rules {
		for _, mark := range r.marks {
			if strings.Contains(text, mark) {
				return &Error{Code: r.code, Line: last}
			}
		}
	}
	return &Error{Code: CodeOther, Line: last}
}

// ReasonOf is the reason of the *Error in err, "" when there is none.
func ReasonOf(err error) Reason {
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return ""
}

// CodeOf is the code of the *Error in err, CodeOther when there is none.
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeOther
}
