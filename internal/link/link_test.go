package link

import (
	"strings"
	"testing"
)

const id = "dQw4w9WgXcQ"

func TestParseAccepts(t *testing.T) {
	for _, text := range []string{
		"https://www.youtube.com/watch?v=" + id,
		"http://youtube.com/watch?list=PLx&v=" + id + "&index=3&t=5s",
		"m.youtube.com/watch?v=" + id,
		"https://m.youtube.com/watch?v=" + id + "&list=PLx",
		"youtube.com/watch?v=" + id,
		"www.youtube.com/watch?v=" + id + "#t=5",
		"youtu.be/" + id + "?si=abc",
		"https://youtu.be/" + id,
		"www.youtu.be/" + id,
		"www.youtube.com/shorts/" + id,
		"https://youtube.com/live/" + id + "?feature=share",
		"HTTPS://WWW.YOUTUBE.COM/watch?v=" + id,
		"  https://youtu.be/" + id + "  ",
		"\n\thttps://www.youtube.com/watch?v=" + id + "\r\n",
		"https://www.youtube.com/shorts/" + id + "/",
		"youtu.be/" + id + "/",
		"https://www.youtube.com/watch?v=" + id + "&list=PLx;y",
	} {
		got, ok := Parse(text)
		if !ok || got != id {
			t.Errorf("Parse(%q) = %q, %v; want %q, true", text, got, ok, id)
		}
	}
	// an id may start with a dash, and uses the whole alphabet
	for _, want := range []string{"-abcdefghij", "_ABCXYZ019-"} {
		for _, text := range []string{"https://youtu.be/" + want, "youtube.com/watch?v=" + want} {
			got, ok := Parse(text)
			if !ok || got != want {
				t.Errorf("Parse(%q) = %q, %v; want %q, true", text, got, ok, want)
			}
		}
	}
}

func TestParseRefuses(t *testing.T) {
	const watch = "https://www.youtube.com/watch?v="
	for _, text := range []string{
		// not a link
		"",
		"   ",
		"hello",
		"some plain text",
		id,
		"watch " + id,
		"look https://youtu.be/" + id,
		"https://youtu.be/" + id + " look",
		"https://youtu.be/" + id + "\nhttps://youtu.be/" + id,
		"https://youtu.be/" + id + "\u00a0x",
		// no video named
		"youtube.com",
		"youtube.com/watch",
		"youtube.com/watch?v=",
		"youtube.com/watch?v",
		"youtube.com/watch?list=PLx",
		"youtube.com?v=" + id,
		"youtube.com/?v=" + id,
		"youtube.com/watch#v=" + id,
		"youtube.com/watch?V=" + id,
		"https://www.youtube.com/playlist?list=PLx",
		"https://www.youtube.com/playlist?v=" + id,
		"https://www.youtube.com/@channel",
		"https://www.youtube.com/" + id,
		"https://www.youtube.com/embed/" + id,
		"https://www.youtube.com/v/" + id,
		"https://www.youtube.com/watch/x?v=" + id,
		"https://www.youtube.com/watch//?v=" + id,
		"https://www.youtube.com//watch?v=" + id,
		"https://www.youtube.com/Watch?v=" + id,
		"https://www.youtube.com/shorts/" + id + "/x",
		"https://www.youtube.com/shorts/",
		"https://www.youtube.com/shorts",
		"https://www.youtube.com/live/" + id + "//",
		"https://www.youtube.com/shorts%2F" + id,
		"https://youtu.be/",
		"https://youtu.be/" + id + "/x",
		"https://youtu.be/shorts/" + id,
		"https://youtu.be/watch?v=" + id,
		// not an id
		watch + id[:10],
		watch + id + "A",
		"https://youtu.be/" + id[:10],
		"https://youtu.be/" + id + "A",
		watch + "dQw4w9WgXc%0A",
		watch + id + "%0A",
		"https://youtu.be/" + id + "%0A",
		"https://youtu.be/dQw4w9WgXc%0A",
		watch + "dQw4w9%20gXcQ",
		watch + "dQw4w9+gXcQ",
		watch + "dQw4w9 gXcQ",
		watch + "dQw4w9WgXc;",
		watch + id + ";ls",
		watch + "$(x)",
		watch + "$(reboot)ab",
		"https://youtu.be/$(x)",
		"https://youtu.be/dQw4w9WgXc.",
		watch + "dQw4w9WgXcЙ",
		// the first v= decides
		watch + "bad&v=" + id,
		watch + "&v=" + id,
		watch + "%zz&v=" + id,
		watch + "dQw4w9;&v=" + id,
		"https://www.youtube.com/watch?v&v=" + id,
		// another host
		"https://youtube.com.evil.com/watch?v=" + id,
		"https://evil.com/youtube.com/watch?v=" + id,
		"evil.com/youtube.com/watch?v=" + id,
		"https://evil.com/watch?v=" + id,
		"https://evil.com/?u=https://youtu.be/" + id,
		"https://notyoutube.com/watch?v=" + id,
		"https://youtube.com@evil.com/watch?v=" + id,
		"youtube.com@evil.com/watch?v=" + id,
		"https://user@youtube.com/watch?v=" + id,
		"https://user:pass@youtube.com/watch?v=" + id,
		"https://@youtube.com/watch?v=" + id,
		"https://youtube.com:443/watch?v=" + id,
		"https://youtube.com:8080/watch?v=" + id,
		"https://youtube.com:/watch?v=" + id,
		"youtube.com:443/watch?v=" + id,
		"https://youtube.com./watch?v=" + id,
		"https://youtu.be./" + id,
		"https://music.youtube.com/watch?v=" + id,
		"https://www.youtube-nocookie.com/watch?v=" + id,
		"https://youtube-nocookie.com/embed/" + id,
		"https://уoutube.com/watch?v=" + id,
		// another scheme, or none that works
		"javascript:alert(1)",
		"javascript://youtube.com/watch?v=" + id,
		"javascript:https://youtu.be/" + id,
		"file:///etc/passwd",
		"file://youtube.com/watch?v=" + id,
		"ftp://youtube.com/watch?v=" + id,
		"https:youtube.com/watch?v=" + id,
		"https:/youtube.com/watch?v=" + id,
		"https:///youtube.com/watch?v=" + id,
		"://youtube.com/watch?v=" + id,
		"//youtube.com/watch?v=" + id,
		"--exec=x://youtube.com/watch?v=" + id,
		"-o youtu.be/" + id,
		// backslashes and control characters
		`https:\\youtube.com\watch?v=` + id,
		`https://youtube.com\@evil.com/watch?v=` + id,
		`https://www.youtube.com/watch?v=` + id + `&x=\`,
		"https://youtu.be/" + id + "\x00",
		"\x00https://youtu.be/" + id,
		"https://youtu.be/dQw4\x00w9WgXcQ",
		"https://you\ttube.com/watch?v=" + id,
		watch + id + "&x=\x01",
		watch + id + "&x=\x7f",
		watch + id + "#\x1b",
		watch + id + "&x=\u0090",
		// too long
		watch + id + "&x=" + strings.Repeat("a", 2048),
		strings.Repeat(" ", 2048) + watch + id,
	} {
		if got, ok := Parse(text); ok || got != "" {
			t.Errorf("Parse(%q) = %q, %v; want \"\", false", text, got, ok)
		}
	}
}

func TestParseLengthLimit(t *testing.T) {
	text := "https://www.youtube.com/watch?v=" + id + "&x="
	text += strings.Repeat("a", 2048-len(text))
	if _, ok := Parse(text); !ok {
		t.Errorf("a link of %d bytes is refused", len(text))
	}
	if _, ok := Parse(text + "a"); ok {
		t.Errorf("a link of %d bytes is accepted", len(text)+1)
	}
}

func TestValidID(t *testing.T) {
	for _, s := range []string{id, "-abcdefghij", "___________", "01234567890"} {
		if !ValidID(s) {
			t.Errorf("ValidID(%q) = false", s)
		}
	}
	for _, s := range []string{
		"", id[:10], id + "A", id + "\n", "\n" + id, "dQw4w9 gXcQ", "dQw4w9/gXcQ",
		"..........a", "dQw4w9WgXc%", "dQw4w9WgXcЙ", "dQw4w9WgX\x00Q",
	} {
		if ValidID(s) {
			t.Errorf("ValidID(%q) = true", s)
		}
	}
}

func TestWatchURL(t *testing.T) {
	want := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	if got := WatchURL(id); got != want {
		t.Errorf("WatchURL(%q) = %q, want %q", id, got, want)
	}
}
