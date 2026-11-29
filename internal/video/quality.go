package video

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Quality is one row of the offer: what is downloaded when it is chosen.
type Quality struct {
	Height    int    // the quality's name: 1080 of «1080p», not the picture's pixels
	Size      int64  // estimated bytes, video + audio, > 0 whenever Duration > 0
	Transcode bool   // the server may convert it while playing
	Default   bool   // the one preselected
	Selector  string // the download tool's -f
}

// classes are the names ClassOf gives, lowest first.
var classes = []int{144, 240, 360, 480, 720, 1080, 1440, 2160, 4320}

// rowClasses may get a row, highest first. Those below lowestRow get one only
// when no higher class has any: one row, for the best of them.
var rowClasses = []int{2160, 1440, 1080, 720, 480, 360, 240, 144}

const lowestRow = 360

// fullHD is the default quality and the highest played without conversion.
const fullHD = 1080

// typicalKbps is the bitrate assumed for a picture that tells neither its size
// nor its bitrate.
var typicalKbps = map[int]float64{
	2160: 20000, 1440: 10000, 1080: 5000, 720: 2500,
	480: 1200, 360: 700, 240: 400, 144: 200,
}

// ClassOf is the quality's name for a picture of this size: 1080 for
// 1920×1080, for the vertical 1080×1920 and for the wide 1920×800.
func ClassOf(width, height int) int {
	short, long := min(width, height), max(width, height)
	for _, class := range classes {
		// a few lines over the name, and no longer than a little over 16:9
		if short <= class+8 && long <= class*176/90 {
			return class
		}
	}
	return classes[len(classes)-1]
}

// Qualities are the rows offered for a video, highest first; none when it has
// no format that gets a row. A row downloads without sound only when no row of
// the video can have it.
func Qualities(in *Info) []Quality {
	pictures := map[int][]*Format{} // by class
	for i := range in.Formats {
		if f := &in.Formats[i]; f.hasPicture() {
			class := ClassOf(int(f.Width), int(f.Height))
			pictures[class] = append(pictures[class], f)
		}
	}
	audio, byLanguage := audioTrack(in.Formats)
	if audio == nil {
		keepSound(pictures)
	}

	var qs []Quality
	for _, class := range rowClasses {
		if class < lowestRow && len(qs) > 0 {
			break
		}
		if len(pictures[class]) > 0 {
			video := chooseVideo(class, pictures[class], audio != nil)
			qs = append(qs, newQuality(class, video, audio, byLanguage, in.Duration))
		}
	}
	if def, ok := Pick(qs, fullHD); ok {
		for i := range qs {
			qs[i].Default = qs[i].Height == def.Height
		}
	}
	return qs
}

// Pick is the row of qs (highest first, as Qualities returns them) for a
// wanted height: that one, else the highest below it, else the lowest; false
// only without rows.
func Pick(qs []Quality, height int) (Quality, bool) {
	for _, q := range qs {
		if q.Height <= height {
			return q, true
		}
	}
	if len(qs) == 0 {
		return Quality{}, false
	}
	return qs[len(qs)-1], true
}

// audioTrack is the audio-only format joined to a video-only one: of the
// highest language preference (the original track), within it AAC, then the
// higher bitrate; nil when there is none. byLanguage: the preferences differ
// and the chosen one is positive, so the selector has to name it.
func audioTrack(formats []Format) (track *Format, byLanguage bool) {
	var tracks []*Format
	for i := range formats {
		if formats[i].audioOnly() {
			tracks = append(tracks, &formats[i])
		}
	}
	if len(tracks) == 0 {
		return nil, false
	}
	track = slices.MinFunc(tracks, func(a, b *Format) int {
		return cmp.Or(
			cmp.Compare(b.preference(), a.preference()),
			trueFirst(isAAC(a.ACodec), isAAC(b.ACodec)),
			cmp.Compare(b.TBR, a.TBR),
		)
	})
	differ := slices.ContainsFunc(tracks, func(f *Format) bool { return f.preference() != track.preference() })
	return track, differ && track.preference() > 0
}

// keepSound drops the video-only pictures when a class that gets a row has a
// format with its own sound: with no track to join, they would download silent.
func keepSound(pictures map[int][]*Format) {
	withSound := func(f *Format) bool { return !f.videoOnly() }
	if !slices.ContainsFunc(rowClasses, func(class int) bool { return slices.ContainsFunc(pictures[class], withSound) }) {
		return
	}
	for class, formats := range pictures {
		pictures[class] = slices.DeleteFunc(formats, (*Format).videoOnly)
	}
}

// chooseVideo is the format of one class that its row downloads. separate: the
// video has an audio-only format.
func chooseVideo(class int, formats []*Format, separate bool) *Format {
	return slices.MinFunc(formats, func(a, b *Format) int {
		return cmp.Or(
			cmp.Compare(codecRank(class, a.VCodec), codecRank(class, b.VCodec)),
			trueFirst(!isHDR(a), !isHDR(b)),
			// with a track to join, a video-only format goes first: «bv»
			// picks it before the selector falls back to «b»
			trueFirst(separate && a.videoOnly(), separate && b.videoOnly()),
			cmp.Compare(b.FPS, a.FPS),
			trueFirst(a.Protocol == "https", b.Protocol == "https"),
			cmp.Compare(b.TBR, a.TBR),
		)
	})
}

// newQuality is the row of class that downloads video, with audio joined to it
// when video has no sound of its own.
func newQuality(class int, video, audio *Format, byLanguage bool, duration float64) Quality {
	q := Quality{
		Height:    class,
		Transcode: !isH264(video.VCodec) || class > fullHD || isHDR(video),
	}
	size := video.size(duration)
	if size == 0 {
		size = bytesAt(typicalKbps[class], duration)
	}
	filter := fmt.Sprintf("[width=%d][height=%d]", int(video.Width), int(video.Height))
	if family := codecFamily(video.VCodec); family != "" {
		filter += "[vcodec^=" + family + "]"
	}

	if !video.videoOnly() {
		q.Selector = "b" + filter
		q.Transcode = q.Transcode || !isAAC(video.ACodec)
	} else {
		q.Selector = "bv" + filter
		if video.DynamicRange == "SDR" {
			q.Selector += "[dynamic_range=SDR]"
		}
		if audio != nil {
			q.Selector += "+ba"
			if isAAC(audio.ACodec) {
				q.Selector += "[acodec^=mp4a]"
			} else {
				q.Transcode = true
			}
			if byLanguage {
				q.Selector += "[language_preference=" + strconv.FormatFloat(audio.preference(), 'f', -1, 64) + "]"
			}
			q.Selector += "/b" + filter
			size += audio.size(duration)
		}
	}
	q.Size = int64(math.Ceil(size))
	return q
}

// size is the format's bytes as far as it tells them, else 0.
func (f *Format) size(duration float64) float64 {
	switch {
	case f.Filesize > 0:
		return f.Filesize
	case f.FilesizeApprox > 0:
		return f.FilesizeApprox
	}
	return bytesAt(f.TBR, duration)
}

func bytesAt(kbps, duration float64) float64 {
	return max(kbps*1000/8*duration, 0)
}

// codecFamily is the name a codec is ranked and filtered by: avc1, h264, av01,
// vp, else its leading letters and digits. The codec's name comes from the
// site, so nothing else of it reaches a selector.
func codecFamily(codec string) string {
	for _, family := range []string{"avc1", "h264", "av01", "vp"} {
		if strings.HasPrefix(codec, family) {
			return family
		}
	}
	end := strings.IndexFunc(codec, func(r rune) bool {
		return !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9')
	})
	if end < 0 {
		return codec
	}
	return codec[:end]
}

// codecRank orders the codecs of a class, the best first: H.264 up to 1080,
// then AV1, then VP9, then the rest (H.264 above 1080 among them).
func codecRank(class int, codec string) int {
	switch {
	case isH264(codec) && class <= fullHD:
		return 0
	case codecFamily(codec) == "av01":
		return 1
	case codecFamily(codec) == "vp":
		return 2
	}
	return 3
}

func isH264(codec string) bool {
	family := codecFamily(codec)
	return family == "avc1" || family == "h264"
}

func isAAC(codec string) bool { return strings.HasPrefix(codec, "mp4a") }

// isHDR is false also for a format that does not tell its range.
func isHDR(f *Format) bool { return f.DynamicRange != "" && f.DynamicRange != "SDR" }

// trueFirst compares for an order that puts true before false.
func trueFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}
