// Package video holds what the download tool tells about a video (its -J JSON)
// and picks the qualities offered for it.
package video

import "encoding/json"

// Format is one entry of the formats list. A number the tool does not know
// (null or absent) is 0.
type Format struct {
	ID             string  `json:"format_id"`
	VCodec         string  `json:"vcodec"` // "none": no picture
	ACodec         string  `json:"acodec"` // "none": no sound
	Ext            string  `json:"ext"`
	Protocol       string  `json:"protocol"`
	DynamicRange   string  `json:"dynamic_range"`
	Width          float64 `json:"width"`
	Height         float64 `json:"height"`
	FPS            float64 `json:"fps"`
	TBR            float64 `json:"tbr"` // kbit/s
	Filesize       float64 `json:"filesize"`
	FilesizeApprox float64 `json:"filesize_approx"`
	// LanguagePreference ranks the audio tracks, the original one highest;
	// absent means -1.
	LanguagePreference *float64 `json:"language_preference"`
	// HasDRM is true, false, "maybe" or null; only true rules the format out.
	HasDRM json.RawMessage `json:"has_drm"`
}

func (f *Format) protected() bool { return string(f.HasDRM) == "true" }

// hasPicture reports a format that can be a row's picture.
func (f *Format) hasPicture() bool {
	return f.VCodec != "" && f.VCodec != "none" && f.Width > 0 && f.Height > 0 && !f.protected()
}

// audioOnly and videoOnly mean what the tool's «ba» and «bv» mean; a format
// with a picture that is not video-only is what its «b» picks.
func (f *Format) audioOnly() bool {
	return f.VCodec == "none" && f.ACodec != "none" && !f.protected()
}

func (f *Format) videoOnly() bool { return f.ACodec == "none" }

func (f *Format) preference() float64 {
	if f.LanguagePreference == nil {
		return -1
	}
	return *f.LanguagePreference
}

// Info is one video.
type Info struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Channel     string  `json:"channel"`
	Uploader    string  `json:"uploader"`
	UploadDate  string  `json:"upload_date"` // YYYYMMDD
	Description string  `json:"description"`
	Thumbnail   string  `json:"thumbnail"`
	LiveStatus  string  `json:"live_status"`
	Duration    float64 `json:"duration"` // seconds
	IsLive      bool    `json:"is_live"`
	AgeLimit    int     `json:"age_limit"`
	// Width and Height are the picture's, of the formats the tool would pick
	// by itself; 0: not told.
	Width   float64  `json:"width"`
	Height  float64  `json:"height"`
	Formats []Format `json:"formats"`
}

// ChannelName is the channel's name, or the uploader's where there is none.
func (i *Info) ChannelName() string {
	if i.Channel != "" {
		return i.Channel
	}
	return i.Uploader
}
