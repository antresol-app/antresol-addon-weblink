// Package library writes a downloaded video into the movie library: its names,
// the .nfo the scanner reads, its pictures, where the files go and whether the
// disk has room for them.
package library

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxTitle is the longest title part of a name, in bytes: with the id and an
// extension the name stays well within what a file system takes.
const maxTitle = 150

// sampleWord is the server scanner's rule for a sample clip: it does not list a
// video whose name matches.
var sampleWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])sample([^\p{L}\p{N}]|$)`)

// Name is the name of a video's folder and, with an extension, of its files:
// "<title> [<id>]", the title made fit for a file name.
func Name(title, id string) string {
	return cleanTitle(title) + idTag(id)
}

// idTag ends the name of the video with this id.
func idTag(id string) string {
	// an id can spell the word too
	return " " + breakSample("["+id+"]")
}

func cleanTitle(title string) string {
	s := strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return ' '
		case unicode.IsControl(r) || reorders(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(title, ""))
	s = strings.Join(strings.Fields(s), " ")
	for {
		// a leading dot would hide the file
		s = strings.Trim(cut(s, maxTitle), ". ")
		// breaking the word makes the title longer, and cutting a title can
		// end it in the word
		broken := breakSample(s)
		if broken == s {
			break
		}
		s = broken
	}
	if s == "" {
		return "Video"
	}
	return s
}

// reorders reports the marks that change the direction of text, and the byte
// order mark: invisible, and able to disguise a name.
func reorders(r rune) bool {
	return r == '\u200e' || r == '\u200f' || r >= '\u202a' && r <= '\u202e' ||
		r >= '\u2066' && r <= '\u2069' || r == '\ufeff'
}

// breakSample puts a "-" into every word of s that sampleWord finds.
func breakSample(s string) string {
	for {
		match := sampleWord.FindStringIndex(s)
		if match == nil {
			return s
		}
		// after the third rune of the match, which is inside the word whether
		// or not the match starts with the character before it
		at := match[0]
		for range 3 {
			_, size := utf8.DecodeRuneInString(s[at:])
			at += size
		}
		s = s[:at] + "-" + s[at:]
	}
}

// cut is the longest start of s of at most n bytes that ends between runes.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
