// Package link reads a video id out of the text a person pasted. It is the
// only way from what a user typed to the download tool's command line: the
// tool is given WatchURL of a valid id, never the text.
package link

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// maxLen is the longest pasted text that is read at all, in bytes.
const maxLen = 2048

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// Parse returns the id of the video that text links to. text must be one link
// and nothing else (spaces around it are ignored), with http://, https:// or
// no scheme, to one of the site's hosts and in one of the forms read below.
// Other query parameters, a playlist's too, are ignored. A link with a user
// name or a port is refused.
func Parse(text string) (id string, ok bool) {
	if len(text) > maxLen {
		return "", false
	}
	text = strings.TrimSpace(text)
	if strings.ContainsFunc(text, func(r rune) bool {
		return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return "", false
	}
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil {
		return "", false
	}
	// the escaped path: %2F does not separate its parts
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	// u.Host keeps the port, so a host written with one matches no case
	switch strings.ToLower(u.Host) {
	case "youtu.be", "www.youtu.be":
		id, ok = strings.CutPrefix(path, "/")
	case "youtube.com", "www.youtube.com", "m.youtube.com":
		if path == "/watch" {
			id, ok = firstV(u.RawQuery)
		} else if id, ok = strings.CutPrefix(path, "/shorts/"); !ok {
			id, ok = strings.CutPrefix(path, "/live/")
		}
	}
	if !ok || !ValidID(id) {
		return "", false
	}
	return id, true
}

// firstV is the value of the query's first v parameter, as written: an id
// needs no escaping. (url.Values would drop a malformed first v and hand out a
// later one.)
func firstV(query string) (string, bool) {
	for param := range strings.SplitSeq(query, "&") {
		if key, value, _ := strings.Cut(param, "="); key == "v" {
			return value, true
		}
	}
	return "", false
}

// ValidID reports whether id has the form of a video id.
func ValidID(id string) bool {
	return idRe.MatchString(id)
}

// WatchURL is the address of the video with a valid id.
func WatchURL(id string) string {
	return "https://www.youtube.com/watch?v=" + id
}
