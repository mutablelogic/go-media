package profile

import (

	// Packages
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

type ChannelLayoutListRequest struct {
	Name        *string `json:"name,omitempty" help:"Filter by channel layout name." placeholder:"5.1" example:"5.1"`
	NumChannels *uint64 `json:"num_channels,omitempty" help:"Filter by number of channels." placeholder:"6" example:"6"`
}

type ChannelLayoutList []ChannelLayout

type ChannelLayout struct {
	Name        string `json:"name" help:"Channel layout name." example:"5.1"`
	NumChannels int    `json:"num_channels" help:"Number of channels." example:"6"`

	// Private context for the channel layout
	ctx *ff.AVChannelLayout
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func NewChannelLayout(ch *ff.AVChannelLayout) *ChannelLayout {
	if ch == nil || !ff.AVUtil_channel_layout_check(ch) {
		return nil
	}
	name, _ := ff.AVUtil_channel_layout_describe(ch)
	return &ChannelLayout{
		Name:        name,
		NumChannels: ch.NumChannels(),
		ctx:         ch,
	}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (r ChannelLayout) String() string {
	return types.Stringify(r)
}

func (r ChannelLayoutList) String() string {
	return types.Stringify(r)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Context returns the underlying FFmpeg channel layout constant.
func (r ChannelLayout) Context() *ff.AVChannelLayout {
	return r.ctx
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS - LIST

// ListChannelLayouts returns standard FFmpeg channel layouts.
func ListChannelLayouts(req ChannelLayoutListRequest) ChannelLayoutList {
	var opaque uintptr
	result := make(ChannelLayoutList, 0, 32)

	matches := func(cl *ChannelLayout) bool {
		if req.Name != nil && cl.Name != *req.Name {
			return false
		}
		if req.NumChannels != nil && uint64(cl.NumChannels) != *req.NumChannels {
			return false
		}
		return true
	}

	for {
		layout := ff.AVUtil_channel_layout_standard(&opaque)
		if layout == nil {
			break
		}
		if channellayout := NewChannelLayout(layout); channellayout != nil && matches(channellayout) {
			result = append(result, *channellayout)
		}
	}

	return result
}
