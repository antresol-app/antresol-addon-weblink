package library

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

const testID = "dQw4w9WgXcQ"

// sampleRule is the core scanner's: a video whose name matches is not listed.
var sampleRule = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])sample([^\p{L}\p{N}]|$)`)

func TestName(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	for _, c := range []struct{ title, want string }{
		{"A plain title", "A plain title"},
		{`a/b\c:d*e?f"g<h>i|j`, "a b c d e f g h i j"},
		{"  a  //  ::  b  ", "a b"},
		{"[4K] 100% real %d %(title)s", "[4K] 100% real %d %(title)s"},
		{"...And Then", "And Then"},
		{".hidden", "hidden"},
		{" . . both ends . . ", "both ends"},
		{"a\x00b\x1fc\u007fd\u0085e\nf", "abcdef"},
		{"a\u200eb\u200fc\u202ad\u202be\u202cf\u202dg\u202eh\u2066i\u2067j\u2068k\u2069l\ufeffm", "abcdefghijklm"},
		{"\u202e.hidden", "hidden"},
		// a family and a flag: joined by U+200D, which stays
		{"👨\u200d👩\u200d👧 and 🏳️\u200d🌈", "👨\u200d👩\u200d👧 and 🏳️\u200d🌈"},
		{"bad\xffbytes\xed\xa0\x80", "badbytes"},
		{"Привет, мир", "Привет, мир"},
		{"", "Video"},
		{`/\:*?"<>|`, "Video"},
		{"...", "Video"},
		{" \x00\u202e. ", "Video"},
		{a(150), a(150)},
		{a(151), a(150)},
		{a(149) + " bcd", a(149)},
		{a(149) + ".bcd", a(149)},
		{a(149) + "ё", a(149)},
		{strings.Repeat("😀", 75), strings.Repeat("😀", 37)},
	} {
		if got, want := Name(c.title, testID), c.want+" ["+testID+"]"; got != want {
			t.Errorf("Name(%q) = %q, want %q", c.title, got, want)
		}
	}
}

func TestNameNeverSkipped(t *testing.T) {
	// "samples" cut to 150 bytes ends in the word; the "-" then costs a letter
	long := strings.Repeat("a", 143) + " samples"
	for _, c := range []struct{ title, want string }{
		{"Sample", "Sam-ple"},
		{"sample", "sam-ple"},
		{"free SAMPLE pack", "free SA-MPLE pack"},
		{"sample sample", "sam-ple sa-mple"},
		{"ſample", "ſam-ple"},
		{"x-sample", "x-sa-mple"},
		{"sam\x00ple", "sam-ple"},
		{"(sample)", "(sa-mple)"},
		{"Examples", "Examples"},
		{"samples", "samples"},
		{long, strings.Repeat("a", 143) + " sa-mpl"},
		{strings.Repeat("sample ", 40), ""},
	} {
		name := Name(c.title, testID)
		if sampleRule.MatchString(name) {
			t.Errorf("Name(%q) = %q: the scanner skips it", c.title, name)
		}
		title := strings.TrimSuffix(name, " ["+testID+"]")
		if title == name || len(title) > 150 || !utf8.ValidString(title) || strings.HasPrefix(name, ".") {
			t.Errorf("Name(%q) = %q: bad form", c.title, name)
		}
		if c.want != "" && title != c.want {
			t.Errorf("Name(%q) = %q, want %q", c.title, title, c.want)
		}
	}
}

// An id is made of letters, digits, - and _, so it can spell the word too.
func TestNameIDNeverSkipped(t *testing.T) {
	for id, want := range map[string]string{
		"Ab-sample-Z": "x [Ab-sa-mple-Z]",
		"sample_abcd": "x [sa-mple_abcd]",
		"abcd_SAMPLE": "x [abcd_SA-MPLE]",
		"samplesabcd": "x [samplesabcd]",
	} {
		got := Name("x", id)
		if got != want || sampleRule.MatchString(got) {
			t.Errorf("Name(x, %q) = %q, want %q", id, got, want)
		}
	}
}
