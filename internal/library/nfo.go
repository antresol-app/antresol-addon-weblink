package library

import (
	"encoding/xml"
	"regexp"
	"strings"
	"time"
)

// maxDescription is how much of a description the .nfo keeps, in runes.
const maxDescription = 5000

// Meta is what the library keeps about a video.
type Meta struct {
	ID, Title, Channel string
	UploadDate         string // YYYYMMDD or ""
	Description        string
	Width, Height      int // the video's picture; 0: not known
	// ServerLang is the server's language ("en", else Russian): the genre is
	// written in it, whoever asked for the video.
	ServerLang string
}

type movieNFO struct {
	XMLName   xml.Name `xml:"movie"`
	Title     string   `xml:"title"`
	Plot      string   `xml:"plot"`
	Premiered string   `xml:"premiered,omitempty"`
	Genre     string   `xml:"genre"`
	// the server must not match the video to a film and rename it
	LockData bool `xml:"lockdata"`
}

// tmdbName is the start of an address from which the scanner would take a film's
// id, wherever in the file it stands.
var tmdbName = regexp.MustCompile(`(?i)themoviedb`)

// NFO is the video's .nfo file, its plot headed by the channel and the date
// written for lang.
func NFO(m Meta, lang string) []byte {
	n := movieNFO{Title: nfoText(m.Title), Genre: genre(m.ServerLang), LockData: true}
	if strings.TrimSpace(n.Title) == "" {
		// the scanner ignores a .nfo without a title
		n.Title = Name("", m.ID)
	}

	var head []string
	if channel := strings.Join(strings.Fields(nfoText(m.Channel)), " "); channel != "" {
		head = append(head, channel)
	}
	if day, err := time.Parse("20060102", m.UploadDate); err == nil {
		n.Premiered = day.Format(time.DateOnly)
		layout := "Jan 2, 2006"
		if lang == "ru" {
			layout = "02.01.2006"
		}
		head = append(head, day.Format(layout))
	}
	n.Plot = strings.Join(head, " · ")

	description := strings.ReplaceAll(strings.ReplaceAll(nfoText(m.Description), "\r\n", "\n"), "\r", "\n")
	if runes := []rune(description); len(runes) > maxDescription {
		description = string(runes[:maxDescription])
	}
	if strings.TrimSpace(description) != "" {
		if n.Plot != "" {
			n.Plot += "\n\n"
		}
		n.Plot += description
	}

	// strings and a bool: this cannot fail
	body, _ := xml.MarshalIndent(n, "", "  ")
	return append(append([]byte(xml.Header), body...), '\n')
}

// genre is what the library files the addon's videos under, in the server's
// language.
func genre(lang string) string {
	if lang == "en" {
		return "From a link"
	}
	return "По ссылке"
}

// nfoText is s without what XML cannot hold, and with a zero-width space that
// keeps an address of a film from being read as one.
func nfoText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == '\ufffe' || r == '\uffff' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	// after the removal, which may join the parts of such an address
	return tmdbName.ReplaceAllString(s, "${0}\u200b")
}
