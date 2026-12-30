package profile

import (

	// Packages
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

type SampleFormatListRequest struct {
	Name     *string `json:"name"`
	IsPlanar *bool   `json:"is_planar,omitempty"`
}

type SampleFormatList []SampleFormat

type SampleFormat struct {
	Name      string `json:"name" help:"Sample format name." example:"fltp"`
	ByteDepth int    `json:"byte_depth" help:"Bytes per sample." example:"4"`
	IsPlanar  bool   `json:"is_planar" help:"Whether planes are stored separately rather than interleaved." example:"true"`

	// Private context for the sample format
	ctx ff.AVSampleFormat
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func NewSampleFormat(samplefmt ff.AVSampleFormat) *SampleFormat {
	if samplefmt == ff.AV_SAMPLE_FMT_NONE {
		return nil
	}
	return &SampleFormat{
		Name:      ff.AVUtil_get_sample_fmt_name(samplefmt),
		ByteDepth: ff.AVUtil_get_bytes_per_sample(samplefmt),
		IsPlanar:  ff.AVUtil_sample_fmt_is_planar(samplefmt),
		ctx:       samplefmt,
	}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (r SampleFormat) String() string {
	return types.Stringify(r)
}

func (r SampleFormatList) String() string {
	return types.Stringify(r)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Context returns the underlying FFmpeg sample format constant.
func (r SampleFormat) Context() ff.AVSampleFormat {
	return r.ctx
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS - LIST

// ListSampleFormats returns all supported sample formats.
func ListSampleFormats(req SampleFormatListRequest) SampleFormatList {
	var opaque uintptr
	result := make(SampleFormatList, 0, 16)

	matches := func(sf *SampleFormat) bool {
		if req.Name != nil && sf.Name != *req.Name {
			return false
		}
		if req.IsPlanar != nil && sf.IsPlanar != *req.IsPlanar {
			return false
		}
		return true
	}

	for {
		samplefmt := ff.AVUtil_next_sample_fmt(&opaque)
		if samplefmt == ff.AV_SAMPLE_FMT_NONE {
			break
		}
		if sampleformat := NewSampleFormat(samplefmt); sampleformat != nil && matches(sampleformat) {
			result = append(result, *sampleformat)
		}
	}

	return result
}
