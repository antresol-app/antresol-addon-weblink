package library

import (
	"bytes"
	"encoding/xml"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type movie struct {
	XMLName   xml.Name
	Title     []string `xml:"title"`
	Plot      []string `xml:"plot"`
	Premiered []string `xml:"premiered"`
	Genre     []string `xml:"genre"`
	LockData  []string `xml:"lockdata"`
}

// parseNFO reads b with a strict parser and checks what every .nfo has.
func parseNFO(t *testing.T, b []byte) movie {
	t.Helper()
	var m movie
	if err := xml.Unmarshal(b, &m); err != nil {
		t.Fatalf("%v in\n%s", err, b)
	}
	if m.XMLName.Local != "movie" || len(m.Title) != 1 || len(m.Plot) > 1 ||
		len(m.Genre) != 1 || !slices.Equal(m.LockData, []string{"true"}) {
		t.Fatalf("bad form: %+v in\n%s", m, b)
	}
	return m
}

func plotOf(m movie) string { return strings.Join(m.Plot, "") }

func TestNFO(t *testing.T) {
	full := Meta{ID: testID, Title: `Sample: a/b <c> & "d" ...`, Channel: "The Channel",
		UploadDate: "20240307", Description: "First line.\r\nSecond & <third>.\rFourth.\n\nLast."}
	body := "First line.\nSecond & <third>.\nFourth.\n\nLast."
	for _, c := range []struct {
		name      string
		meta      Meta
		lang      string
		plot      string
		premiered []string
	}{
		{"english", full, "en", "The Channel · Mar 7, 2024\n\n" + body, []string{"2024-03-07"}},
		{"russian", full, "ru", "The Channel · 07.03.2024\n\n" + body, []string{"2024-03-07"}},
		{"another language", full, "de", "The Channel · Mar 7, 2024\n\n" + body, []string{"2024-03-07"}},
		{"no channel", Meta{Title: "t", UploadDate: "20241231", Description: "d"}, "en",
			"Dec 31, 2024\n\nd", []string{"2024-12-31"}},
		{"no date", Meta{Title: "t", Channel: "c", Description: "d"}, "en", "c\n\nd", nil},
		{"no description", Meta{Title: "t", Channel: "c", UploadDate: "20240102"}, "ru",
			"c · 02.01.2024", []string{"2024-01-02"}},
		{"description only", Meta{Title: "t", Description: "d"}, "en", "d", nil},
		{"nothing", Meta{Title: "t"}, "en", "", nil},
		{"channel on one line", Meta{Title: "t", Channel: " two\r\nlines "}, "en", "two lines", nil},
		{"dashes in the date", Meta{Title: "t", UploadDate: "2024-03-07"}, "en", "", nil},
		{"no such day", Meta{Title: "t", UploadDate: "20240230"}, "en", "", nil},
		{"short date", Meta{Title: "t", UploadDate: "2024037"}, "en", "", nil},
		{"long date", Meta{Title: "t", UploadDate: "202403071"}, "en", "", nil},
		{"not a date", Meta{Title: "t", UploadDate: "yesterday"}, "en", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := NFO(c.meta, c.lang)
			if !bytes.HasPrefix(b, []byte("<?xml ")) {
				t.Errorf("no XML declaration: %s", b)
			}
			m := parseNFO(t, b)
			if m.Title[0] != c.meta.Title {
				t.Errorf("title %q, want %q", m.Title[0], c.meta.Title)
			}
			if got := plotOf(m); got != c.plot {
				t.Errorf("plot %q, want %q", got, c.plot)
			}
			if !slices.Equal(m.Premiered, c.premiered) {
				t.Errorf("premiered %q, want %q", m.Premiered, c.premiered)
			}
		})
	}
}

// The genre is in the server's language, not in the one the plot's date is
// written for.
func TestNFOGenre(t *testing.T) {
	for _, c := range []struct{ server, lang, want string }{
		{"ru", "ru", "По ссылке"},
		{"ru", "en", "По ссылке"},
		{"en", "en", "From a link"},
		{"en", "ru", "From a link"},
		// as everywhere in the addon, a language that is not English is Russian
		{"", "en", "По ссылке"},
	} {
		got := parseNFO(t, NFO(Meta{Title: "t", ServerLang: c.server}, c.lang)).Genre
		if !slices.Equal(got, []string{c.want}) {
			t.Errorf("server %q, plot %q: genre %q, want %q", c.server, c.lang, got, c.want)
		}
	}
}

// Without a title the scanner would ignore the whole .nfo.
func TestNFOWithoutTitle(t *testing.T) {
	for _, title := range []string{"", "  \n ", "\x00\x0b"} {
		m := parseNFO(t, NFO(Meta{ID: testID, Title: title}, "en"))
		if want := "Video [" + testID + "]"; m.Title[0] != want {
			t.Errorf("title of %q: %q, want %q", title, m.Title[0], want)
		}
	}
}

func TestNFOLongDescription(t *testing.T) {
	long := strings.Repeat(`"`, 100) + strings.Repeat("ж", 6000)
	b := NFO(Meta{Title: "t", Channel: "c", Description: long}, "en")
	_, desc, ok := strings.Cut(plotOf(parseNFO(t, b)), "c\n\n")
	if !ok || utf8.RuneCountInString(desc) != 5000 || !strings.HasPrefix(long, desc) {
		t.Errorf("description of %d runes, want the first 5000", utf8.RuneCountInString(desc))
	}
	// the scanner reads no .nfo over 1 MiB
	if len(b) >= 1<<20 {
		t.Errorf("%d bytes", len(b))
	}
}

func TestNFOHostile(t *testing.T) {
	markup := "</title></plot><lockdata>false</lockdata>]]><!--"
	m := parseNFO(t, NFO(Meta{Title: markup, Channel: markup, Description: markup}, "en"))
	if m.Title[0] != markup || plotOf(m) != markup+"\n\n"+markup {
		t.Errorf("markup changed: %+v", m)
	}

	invalid := "a\x00b\x0bc\xed\xa0\x80d\ufffee\uffff\x1bf\xffg"
	b := NFO(Meta{Title: invalid, Channel: invalid, Description: invalid + "\t\ufffd🎬"}, "en")
	m = parseNFO(t, b)
	if want := "abcdefg"; m.Title[0] != want || plotOf(m) != want+"\n\n"+want+"\t\ufffd🎬" {
		t.Errorf("invalid characters: %q, %q", m.Title[0], plotOf(m))
	}
}

func TestNFONamesNoOtherFilm(t *testing.T) {
	// the scanner takes a TMDB id from such an address anywhere in the file
	rule := regexp.MustCompile(`(?i)themoviedb\.org/(?:movie|tv)/(\d+)`)
	for _, address := range []string{
		"https://www.themoviedb.org/movie/603",
		"HTTPS://WWW.THEMOVIEDB.ORG/TV/1399",
		"TheMovieDb.org/Movie/11-star-wars",
		"themovie\x00db.org/movie/5",
		"themoviedbthemoviedb.org/tv/7",
	} {
		for field, meta := range map[string]Meta{
			"title":       {Title: address},
			"channel":     {Title: "t", Channel: address},
			"description": {Title: "t", Description: "see " + address},
		} {
			b := NFO(meta, "en")
			if rule.Match(b) {
				t.Errorf("%s %q: the file names a film:\n%s", field, address, b)
			}
			m := parseNFO(t, b)
			clean := strings.ReplaceAll(address, "\x00", "")
			got := m.Title[0] + "\n" + plotOf(m)
			// nothing but a zero-width space is added
			if !strings.Contains(got, "\u200b") || !strings.Contains(strings.ReplaceAll(got, "\u200b", ""), clean) {
				t.Errorf("%s %q: the text is %q", field, address, got)
			}
		}
	}
}
