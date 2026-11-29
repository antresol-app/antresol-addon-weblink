package video

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// picture is a video-only format as the download tool lists it.
func picture(w, h float64, codec string) Format {
	return Format{VCodec: codec, ACodec: "none", Protocol: "https", DynamicRange: "SDR", Width: w, Height: h, FPS: 30, TBR: 1000}
}

// sound is an audio-only format.
func sound(codec string, tbr float64) Format {
	return Format{VCodec: "none", ACodec: codec, Protocol: "https", TBR: tbr}
}

// both is a format with its own sound.
func both(w, h float64, vcodec, acodec string) Format {
	f := picture(w, h, vcodec)
	f.ACodec = acodec
	return f
}

func preferred(f Format, p float64) Format {
	f.LanguagePreference = &p
	return f
}

func sized(f Format, bytes float64) Format {
	f.Filesize = bytes
	return f
}

func ranged(f Format, dynamicRange string) Format {
	f.DynamicRange = dynamicRange
	return f
}

func qualities(formats ...Format) []Quality {
	return Qualities(&Info{Duration: 100, Formats: formats})
}

func heights(qs []Quality) []int {
	out := []int{}
	for _, q := range qs {
		out = append(out, q.Height)
	}
	return out
}

// defaults are the heights marked as the default one.
func defaults(qs []Quality) []int {
	out := []int{}
	for _, q := range qs {
		if q.Default {
			out = append(out, q.Height)
		}
	}
	return out
}

// only is the single row of qs.
func only(t *testing.T, qs []Quality) Quality {
	t.Helper()
	if len(qs) != 1 {
		t.Fatalf("rows %v, want one", heights(qs))
	}
	return qs[0]
}

func check(t *testing.T, q Quality, selector string, transcode bool) {
	t.Helper()
	if q.Selector != selector {
		t.Errorf("%dp: selector\n  %s\nwant\n  %s", q.Height, q.Selector, selector)
	}
	if q.Transcode != transcode {
		t.Errorf("%dp: transcode = %v, want %v", q.Height, q.Transcode, transcode)
	}
}

func TestClassOf(t *testing.T) {
	for _, c := range []struct{ w, h, want int }{
		{1920, 1080, 1080},
		{1080, 1920, 1080},
		{720, 1280, 720},
		{1920, 800, 1080},
		{2560, 1066, 1440},
		{3840, 1600, 2160},
		{4096, 2160, 2160},
		{7680, 4320, 4320},
		{1440, 1080, 1080},
		{640, 480, 480},
		{854, 356, 480},
		{1280, 534, 720},
		{640, 360, 360},
		{426, 240, 240},
		{256, 144, 144},
		{15360, 8640, 4320},
	} {
		if got := ClassOf(c.w, c.h); got != c.want {
			t.Errorf("ClassOf(%d, %d) = %d, want %d", c.w, c.h, got, c.want)
		}
	}
}

func TestInfoJSON(t *testing.T) {
	const raw = `{
		"id": "dQw4w9WgXcQ", "title": "T", "channel": "C", "uploader": "U",
		"upload_date": "20240131", "description": "D", "thumbnail": "https://example.com/t.jpg",
		"live_status": "not_live", "duration": 212.5, "is_live": false, "age_limit": 18,
		"formats": [
			{"format_id": "137", "vcodec": "avc1.640028", "acodec": "none", "ext": "mp4",
			 "protocol": "https", "dynamic_range": "SDR", "width": 1920, "height": 1080,
			 "fps": 25, "tbr": 4400.5, "filesize": 100, "filesize_approx": 200, "has_drm": false},
			{"format_id": "140", "vcodec": "none", "acodec": "mp4a.40.2", "width": null, "height": null,
			 "fps": null, "filesize": null, "dynamic_range": null, "language_preference": 10, "has_drm": "maybe"},
			{"format_id": "x", "vcodec": null, "acodec": null, "language_preference": null, "has_drm": true}
		]}`
	var in Info
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	if in.ID != "dQw4w9WgXcQ" || in.Title != "T" || in.Channel != "C" || in.Uploader != "U" ||
		in.UploadDate != "20240131" || in.Description != "D" || in.Thumbnail != "https://example.com/t.jpg" ||
		in.LiveStatus != "not_live" || in.Duration != 212.5 || in.IsLive || in.AgeLimit != 18 || len(in.Formats) != 3 {
		t.Fatalf("info = %+v", in)
	}
	f := in.Formats[0]
	if f.ID != "137" || f.VCodec != "avc1.640028" || f.ACodec != "none" || f.Ext != "mp4" || f.Protocol != "https" ||
		f.DynamicRange != "SDR" || f.Width != 1920 || f.Height != 1080 || f.FPS != 25 || f.TBR != 4400.5 ||
		f.Filesize != 100 || f.FilesizeApprox != 200 || f.LanguagePreference != nil || string(f.HasDRM) != "false" {
		t.Errorf("formats[0] = %+v", f)
	}
	if p := in.Formats[1].LanguagePreference; p == nil || *p != 10 {
		t.Errorf("formats[1].language_preference = %v, want 10", p)
	}
	if got := string(in.Formats[2].HasDRM); got != "true" {
		t.Errorf("formats[2].has_drm = %q, want true", got)
	}
	// the unsure «maybe» stays usable
	check(t, only(t, Qualities(&in)),
		"bv[width=1920][height=1080][vcodec^=avc1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=avc1]", false)
}

func TestChannelName(t *testing.T) {
	if got := (&Info{Channel: "C", Uploader: "U"}).ChannelName(); got != "C" {
		t.Errorf("ChannelName() = %q, want C", got)
	}
	if got := (&Info{Uploader: "U"}).ChannelName(); got != "U" {
		t.Errorf("ChannelName() = %q, want U", got)
	}
}

func TestQualitiesH264(t *testing.T) {
	storyboard := Format{VCodec: "none", ACodec: "none", Protocol: "mhtml", Width: 320, Height: 180}
	qs := qualities(
		storyboard,
		sound("opus", 160),
		sound("mp4a.40.2", 128),
		picture(1280, 720, "avc1.4d401f"),
		picture(1920, 1080, "vp9"),
		picture(1920, 1080, "avc1.640028"),
		picture(1920, 1080, "av01.0.08M.08"),
		picture(3840, 2160, "vp9"),
		picture(3840, 2160, "av01.0.12M.08"),
	)
	if got := heights(qs); !slices.Equal(got, []int{2160, 1080, 720}) {
		t.Fatalf("heights = %v, want [2160 1080 720]", got)
	}
	if got := defaults(qs); !slices.Equal(got, []int{1080}) {
		t.Errorf("default rows %v, want [1080]", got)
	}
	check(t, qs[0], "bv[width=3840][height=2160][vcodec^=av01][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=3840][height=2160][vcodec^=av01]", true)
	check(t, qs[1], "bv[width=1920][height=1080][vcodec^=avc1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=avc1]", false)
	check(t, qs[2], "bv[width=1280][height=720][vcodec^=avc1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1280][height=720][vcodec^=avc1]", false)
}

func TestQualitiesNoH264(t *testing.T) {
	q := only(t, qualities(sound("mp4a.40.2", 128), picture(1920, 1080, "vp9"), picture(1920, 1080, "av01.0.08M.08")))
	check(t, q, "bv[width=1920][height=1080][vcodec^=av01][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=av01]", true)

	for _, codec := range []string{"vp9", "vp09.00.40.08"} {
		q = only(t, qualities(sound("mp4a.40.2", 128), picture(1920, 1080, codec), picture(1920, 1080, "hev1.1.6.L120")))
		check(t, q, "bv[width=1920][height=1080][vcodec^=vp][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=vp]", true)
	}

	// a codec the ranking does not know is named by its first part
	q = only(t, qualities(sound("mp4a.40.2", 128), picture(1920, 1080, "hev1.1.6.L120")))
	check(t, q, "bv[width=1920][height=1080][vcodec^=hev1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=hev1]", true)

	// the other spelling of H.264
	q = only(t, qualities(sound("mp4a.40.2", 128), picture(1920, 1080, "av01.0.08M.08"), picture(1920, 1080, "h264")))
	check(t, q, "bv[width=1920][height=1080][vcodec^=h264][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=h264]", false)
}

func TestQualitiesH264Above1080(t *testing.T) {
	// above 1080 H.264 comes after AV1 and VP9
	q := only(t, qualities(sound("mp4a.40.2", 128), picture(2560, 1440, "avc1.640032"), picture(2560, 1440, "vp9")))
	check(t, q, "bv[width=2560][height=1440][vcodec^=vp][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=2560][height=1440][vcodec^=vp]", true)

	q = only(t, qualities(sound("mp4a.40.2", 128), picture(2560, 1440, "avc1.640032")))
	check(t, q, "bv[width=2560][height=1440][vcodec^=avc1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=2560][height=1440][vcodec^=avc1]", true)
}

// Within one codec: SDR, then the higher fps, then https, then the higher
// bitrate. Each pair differs in size, which tells the one chosen.
func TestQualitiesOrderWithinCodec(t *testing.T) {
	base := picture(1920, 1080, "avc1.640028")
	with := func(change func(*Format)) Format {
		f := base
		change(&f)
		return f
	}
	for name, pair := range map[string][2]Format{
		"SDR over fps": {
			base,
			with(func(f *Format) { f.DynamicRange, f.FPS = "HDR10", 60 }),
		},
		"fps over https": {
			with(func(f *Format) { f.FPS, f.Protocol = 60, "m3u8_native" }),
			base,
		},
		"https over bitrate": {
			base,
			with(func(f *Format) { f.Protocol, f.TBR = "m3u8_native", 9000 }),
		},
		"bitrate": {
			with(func(f *Format) { f.TBR = 2000 }),
			base,
		},
	} {
		want, other := sized(pair[0], 111), sized(pair[1], 222)
		for _, formats := range [][]Format{{want, other}, {other, want}} {
			if q := only(t, qualities(formats...)); q.Size != 111 {
				t.Errorf("%s: size %d, want 111", name, q.Size)
			}
		}
	}
}

func TestQualitiesPrefersSDR(t *testing.T) {
	hdr := ranged(picture(3840, 1600, "av01.0.12M.10"), "HDR10")
	hdr.FPS, hdr.TBR = 60, 20000
	q := only(t, qualities(hdr, picture(3840, 2160, "av01.0.12M.08"), sound("mp4a.40.2", 128)))
	check(t, q, "bv[width=3840][height=2160][vcodec^=av01][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=3840][height=2160][vcodec^=av01]", true)

	q = only(t, qualities(ranged(picture(1920, 1080, "vp09.02.40.10"), "HDR10"), sound("mp4a.40.2", 128)))
	check(t, q, "bv[width=1920][height=1080][vcodec^=vp]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=vp]", true)

	// HDR is converted for most screens, whatever its codec
	q = only(t, qualities(ranged(picture(1920, 1080, "avc1.6e0028"), "HLG"), sound("mp4a.40.2", 128)))
	check(t, q, "bv[width=1920][height=1080][vcodec^=avc1]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=avc1]", true)

	// a format that does not say its range cannot be filtered by it
	q = only(t, qualities(ranged(picture(1920, 1080, "avc1.640028"), ""), sound("mp4a.40.2", 128)))
	check(t, q, "bv[width=1920][height=1080][vcodec^=avc1]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=avc1]", false)
}

func TestQualitiesOriginalAudio(t *testing.T) {
	video := sized(picture(1920, 1080, "avc1.640028"), 1000)
	const head = "bv[width=1920][height=1080][vcodec^=avc1][dynamic_range=SDR]"
	const tail = "/b[width=1920][height=1080][vcodec^=avc1]"

	q := only(t, qualities(video,
		sized(preferred(sound("mp4a.40.2", 256), -1), 70),
		sized(preferred(sound("mp4a.40.2", 128), 10), 30),
		sized(preferred(sound("opus", 160), 10), 50),
	))
	check(t, q, head+"+ba[acodec^=mp4a][language_preference=10]"+tail, false)
	if q.Size != 1030 {
		t.Errorf("size = %d, want the video and the original AAC track, 1030", q.Size)
	}

	// the original comes in Opus alone, the dub has AAC
	q = only(t, qualities(video,
		preferred(sound("mp4a.40.2", 256), -1),
		sized(preferred(sound("opus", 160), 10), 50),
		sized(preferred(sound("opus", 70), 10), 20),
	))
	check(t, q, head+"+ba[language_preference=10]"+tail, true)
	if q.Size != 1050 {
		t.Errorf("size = %d, want 1050", q.Size)
	}

	// a dub without a preference counts as -1
	q = only(t, qualities(video, sound("mp4a.40.2", 256), preferred(sound("mp4a.40.2", 128), 10)))
	check(t, q, head+"+ba[acodec^=mp4a][language_preference=10]"+tail, false)

	// all preferences equal: nothing to choose by language
	q = only(t, qualities(video, preferred(sound("mp4a.40.2", 256), 10), preferred(sound("mp4a.40.2", 128), 10)))
	check(t, q, head+"+ba[acodec^=mp4a]"+tail, false)
	q = only(t, qualities(video, preferred(sound("opus", 160), -1), sound("opus", 70)))
	check(t, q, head+"+ba"+tail, true)

	// they differ, but none is positive
	q = only(t, qualities(video, preferred(sound("mp4a.40.2", 256), -10), sound("mp4a.40.2", 128)))
	check(t, q, head+"+ba[acodec^=mp4a]"+tail, false)

	// a protected track is not there
	protected := preferred(sound("mp4a.40.2", 128), 10)
	protected.HasDRM = json.RawMessage("true")
	q = only(t, qualities(video, protected, sound("opus", 70)))
	check(t, q, head+"+ba"+tail, true)

	// a track of an unnamed codec is still sound
	q = only(t, qualities(video, sound("", 128)))
	check(t, q, head+"+ba"+tail, true)
}

func TestQualitiesMuxedAndSilent(t *testing.T) {
	q := only(t, qualities(sized(both(640, 360, "avc1.42001E", "mp4a.40.2"), 500)))
	check(t, q, "b[width=640][height=360][vcodec^=avc1]", false)
	if q.Size != 500 {
		t.Errorf("size = %d, want 500", q.Size)
	}

	q = only(t, qualities(both(640, 360, "avc1.42001E", "opus")))
	check(t, q, "b[width=640][height=360][vcodec^=avc1]", true)

	q = only(t, qualities(sized(picture(1920, 1080, "avc1.640028"), 700)))
	check(t, q, "bv[width=1920][height=1080][vcodec^=avc1][dynamic_range=SDR]", false)
	if q.Size != 700 {
		t.Errorf("size = %d, want 700", q.Size)
	}

	// without a separate track, a format with its own sound goes first, even
	// in a worse codec
	q = only(t, qualities(picture(640, 360, "avc1.4d401e"), both(640, 360, "vp9", "opus")))
	check(t, q, "b[width=640][height=360][vcodec^=vp]", true)
}

func TestQualitiesMuxedBesideSeparate(t *testing.T) {
	// bv picks the video-only format, so its size counts, not the muxed one's
	muxed := sized(both(640, 360, "avc1.42001E", "mp4a.40.2"), 500)
	muxed.TBR = 5000
	q := only(t, qualities(muxed, sized(picture(640, 360, "avc1.4d401e"), 300), sized(sound("mp4a.40.2", 128), 30)))
	check(t, q, "bv[width=640][height=360][vcodec^=avc1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=640][height=360][vcodec^=avc1]", false)
	if q.Size != 330 {
		t.Errorf("size = %d, want 330", q.Size)
	}

	// the only H.264 has its own sound: it is taken as it is
	q = only(t, qualities(muxed, picture(640, 360, "av01.0.01M.08"), sized(sound("opus", 128), 30)))
	check(t, q, "b[width=640][height=360][vcodec^=avc1]", false)
	if q.Size != 500 {
		t.Errorf("size = %d, want 500", q.Size)
	}
}

// With no audio-only format a video-only one downloads silent: while the
// video has sound in a format, no row is offered without it.
func TestQualitiesNoSilentRow(t *testing.T) {
	muxed := both(640, 360, "avc1.42001E", "mp4a.40.2")
	q := only(t, qualities(picture(1920, 1080, "avc1.640028"), picture(1280, 720, "avc1.4d401f"), muxed, picture(640, 360, "avc1.4d401e")))
	if q.Height != 360 || !q.Default {
		t.Errorf("row %+v, want 360, the default", q)
	}
	check(t, q, "b[width=640][height=360][vcodec^=avc1]", false)

	qs := qualities(both(1280, 720, "avc1.4d401f", "mp4a.40.2"), picture(1920, 1080, "avc1.640028"), muxed)
	if got := heights(qs); !slices.Equal(got, []int{720, 360}) {
		t.Errorf("heights = %v, want [720 360]", got)
	}

	// below the ladder: the format with sound gets the row
	q = only(t, qualities(picture(1920, 1080, "vp9"), both(426, 240, "avc1.4d4015", "mp4a.40.2")))
	check(t, q, "b[width=426][height=240][vcodec^=avc1]", false)

	// sound that gets no row (above 2160, or protected) leaves the rows as they are
	protected := muxed
	protected.HasDRM = json.RawMessage("true")
	for name, other := range map[string]Format{"4320": both(7680, 4320, "vp9", "opus"), "protected": protected} {
		if got := heights(qualities(picture(1920, 1080, "vp9"), other)); !slices.Equal(got, []int{1080}) {
			t.Errorf("%s: heights = %v, want [1080]", name, got)
		}
	}

	// with a track to join every row has sound
	qs = qualities(picture(1920, 1080, "avc1.640028"), muxed, sound("mp4a.40.2", 128))
	if got := heights(qs); !slices.Equal(got, []int{1080, 360}) {
		t.Fatalf("heights = %v, want [1080 360]", got)
	}
	check(t, qs[0], "bv[width=1920][height=1080][vcodec^=avc1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1920][height=1080][vcodec^=avc1]", false)
}

func TestQualitiesBelowLadder(t *testing.T) {
	qs := qualities(picture(256, 144, "avc1.4d400c"), picture(426, 240, "avc1.4d4015"), sound("mp4a.40.2", 128))
	q := only(t, qs)
	if q.Height != 240 || !q.Default {
		t.Errorf("row %+v, want 240, the default", q)
	}
	check(t, q, "bv[width=426][height=240][vcodec^=avc1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=426][height=240][vcodec^=avc1]", false)

	// an old upload, 4:3
	q = only(t, qualities(both(320, 240, "h264", "mp4a.40.2")))
	if q.Height != 240 {
		t.Errorf("height = %d, want 240", q.Height)
	}

	q = only(t, qualities(picture(256, 144, "avc1.4d400c")))
	if q.Height != 144 || !q.Default || q.Size <= 0 {
		t.Errorf("row %+v, want 144, the default, with a size", q)
	}

	// no row below 360 while there is one from 360 up
	qs = qualities(picture(426, 240, "avc1.4d4015"), picture(640, 360, "avc1.4d401e"))
	if got := heights(qs); !slices.Equal(got, []int{360}) {
		t.Errorf("heights = %v, want [360]", got)
	}
}

func TestQualitiesVerticalAndWide(t *testing.T) {
	// a vertical video
	qs := qualities(picture(720, 1280, "avc1.4d401f"), picture(1080, 1920, "avc1.640028"), sound("mp4a.40.2", 128))
	if got := heights(qs); !slices.Equal(got, []int{1080, 720}) {
		t.Fatalf("heights = %v, want [1080 720]", got)
	}
	check(t, qs[0], "bv[width=1080][height=1920][vcodec^=avc1][dynamic_range=SDR]+ba[acodec^=mp4a]/b[width=1080][height=1920][vcodec^=avc1]", false)

	// a 2.4:1 film
	qs = qualities(picture(1920, 800, "avc1.640028"), picture(3840, 1600, "vp9"))
	if got := heights(qs); !slices.Equal(got, []int{2160, 1080}) {
		t.Errorf("heights = %v, want [2160 1080]", got)
	}
}

func TestQualitiesDefault(t *testing.T) {
	for _, c := range []struct {
		sizes [][2]float64
		want  int
	}{
		{[][2]float64{{3840, 2160}, {1920, 1080}, {640, 360}}, 1080},
		{[][2]float64{{3840, 2160}, {1280, 720}, {854, 480}}, 720},
		{[][2]float64{{3840, 2160}, {2560, 1440}}, 1440},
		{[][2]float64{{854, 480}}, 480},
	} {
		var formats []Format
		for _, s := range c.sizes {
			formats = append(formats, picture(s[0], s[1], "vp9"))
		}
		if got := defaults(qualities(formats...)); !slices.Equal(got, []int{c.want}) {
			t.Errorf("%v: default rows %v, want [%d]", c.sizes, got, c.want)
		}
	}
}

func TestQualitiesDropsDRMAnd4320(t *testing.T) {
	drm := func(f Format, v string) Format {
		f.HasDRM = json.RawMessage(v)
		return f
	}
	qs := qualities(
		drm(picture(1920, 1080, "avc1.640028"), "true"),
		drm(picture(1920, 1080, "vp9"), "maybe"),
		drm(picture(1280, 720, "avc1.4d401f"), "true"),
		picture(7680, 4320, "av01.0.17M.08"),
	)
	if got := heights(qs); !slices.Equal(got, []int{1080}) {
		t.Fatalf("heights = %v, want [1080]", got)
	}
	check(t, qs[0], "bv[width=1920][height=1080][vcodec^=vp][dynamic_range=SDR]", true)

	for name, formats := range map[string][]Format{
		"nothing":         nil,
		"only 4320":       {picture(7680, 4320, "av01.0.17M.08")},
		"only sound":      {sound("mp4a.40.2", 128)},
		"only protected":  {drm(picture(1920, 1080, "avc1.640028"), "true")},
		"unknown picture": {picture(1920, 1080, ""), picture(1920, 1080, "none"), picture(0, 1080, "vp9"), picture(1920, 0, "vp9")},
	} {
		if qs := qualities(formats...); len(qs) != 0 {
			t.Errorf("%s: rows %v, want none", name, heights(qs))
		}
	}
}

// A codec name comes from the site: no more than a word of it reaches the
// selector.
func TestQualitiesSelectorKeepsCodecNamesOut(t *testing.T) {
	for codec, filter := range map[string]string{
		"avc1]+ba/b[x":    "[vcodec^=avc1]",
		"vp9,worst":       "[vcodec^=vp]",
		"odd]/worst[a=":   "[vcodec^=odd]",
		"theora":          "[vcodec^=theora]",
		"]/worst":         "",
		"  --exec=reboot": "",
	} {
		q := only(t, qualities(picture(640, 360, codec)))
		want := "bv[width=640][height=360]" + filter + "[dynamic_range=SDR]"
		if q.Selector != want || strings.Contains(q.Selector, "worst") {
			t.Errorf("codec %q: selector %q, want %q", codec, q.Selector, want)
		}
	}
}

func TestQualitySize(t *testing.T) {
	video := picture(1920, 1080, "avc1.640028")
	video.TBR = 800
	size := func(duration float64, formats ...Format) int64 {
		return only(t, Qualities(&Info{Duration: duration, Formats: formats})).Size
	}

	f := video
	f.Filesize, f.FilesizeApprox = 5000, 6000
	if got := size(100, f); got != 5000 {
		t.Errorf("filesize: %d, want 5000", got)
	}
	f.Filesize = 0
	if got := size(100, f); got != 6000 {
		t.Errorf("filesize_approx: %d, want 6000", got)
	}
	// 800 kbit/s for 100 s
	if got := size(100, video); got != 10_000_000 {
		t.Errorf("tbr: %d, want 10000000", got)
	}
	// and the audio, by the same rules: 128 kbit/s for 100 s
	if got := size(100, video, sound("mp4a.40.2", 128)); got != 11_600_000 {
		t.Errorf("video and audio: %d, want 11600000", got)
	}
	if got := size(100, video, sound("mp4a.40.2", 0)); got != 10_000_000 {
		t.Errorf("audio that tells nothing: %d, want 10000000", got)
	}

	// a format that tells nothing: 8 s at the class's Mbit/s
	for _, c := range []struct {
		w, h float64
		want int64
	}{
		{3840, 2160, 20_000_000},
		{2560, 1440, 10_000_000},
		{1920, 1080, 5_000_000},
		{1280, 720, 2_500_000},
		{854, 480, 1_200_000},
		{640, 360, 700_000},
		{426, 240, 400_000},
		{256, 144, 200_000},
	} {
		blank := picture(c.w, c.h, "vp9")
		blank.TBR = 0
		if got := size(8, blank); got != c.want {
			t.Errorf("%gx%g: %d, want %d", c.w, c.h, got, c.want)
		}
		if got := size(0.000001, blank); got <= 0 {
			t.Errorf("%gx%g, a moment long: %d, want more than 0", c.w, c.h, got)
		}
	}
}

func TestPick(t *testing.T) {
	qs := []Quality{{Height: 2160}, {Height: 1080}, {Height: 480}}
	for _, c := range []struct{ ask, want int }{
		{2160, 2160},
		{1080, 1080},
		{480, 480},
		{4320, 2160},
		{1440, 1080},
		{720, 480},
		{360, 480},
		{0, 480},
	} {
		got, ok := Pick(qs, c.ask)
		if !ok || got.Height != c.want {
			t.Errorf("Pick(%d) = %d, %v; want %d", c.ask, got.Height, ok, c.want)
		}
	}
	if got, ok := Pick(nil, 1080); ok {
		t.Errorf("Pick of no rows = %+v, true", got)
	}
}
