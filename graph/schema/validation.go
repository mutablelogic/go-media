package schema

import (
	"encoding/json"
	"errors"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	types "github.com/mutablelogic/go-media/internal/types"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Validation is what's known about a graph before it runs: why it can't, or
// what it will produce
type Validation struct {
	Problems []Problem    `json:"problems,omitempty" help:"Why the graph can't run."`
	Links    []LinkFormat `json:"links,omitempty" help:"The format of each link's frames, when the graph can run."`

	Profiles []TargetProfile `json:"profiles,omitempty" help:"How each target's streams are encoded, when the graph can run."`
}

// TargetProfile is how a target's stream is encoded
type TargetProfile struct {
	Pad      Pad             `json:"pad" help:"The target's input pad." example:"out:0"`
	Codec    string          `json:"codec" help:"The encoder." example:"libx264"`
	Hardware string          `json:"hardware,omitempty" help:"The type of device it's on, when it's given frames there or was chosen, or none when software was chosen." example:"vaapi"`
	Device   string          `json:"device,omitempty" help:"Which device." example:"/dev/dri/renderD128"`
	Bitrate  int64           `json:"bitrate,omitempty" help:"Bits a second, or left out for the encoder's default." example:"2000000"`
	Format   Format          `json:"format" help:"The format the encoder is given."`
	Options  json.RawMessage `json:"options,omitempty" help:"The encoder's own options."`
}

// Problem is a reason a graph can't run
type Problem struct {
	Node    string `json:"node,omitempty" help:"The node it's about, or empty for the whole graph." example:"small"`
	Message string `json:"message" help:"What the problem is." example:"input pad 0 isn't linked"`
}

// LinkFormat is a link, and the format of its frames
type LinkFormat struct {
	Link
	Format    Format  `json:"format" help:"The format from the output pad."`
	Converted *Format `json:"converted,omitempty" help:"The format to the input pad, when FFmpeg converts the frames between the two."`
}

// Format is what a link's frames are
type Format struct {
	Type              MediaType `json:"type" help:"What the frames are." enum:"video,audio" example:"video"`
	TimeBase          string    `json:"time_base" help:"The unit of timestamps, in seconds." example:"1/25"`
	Width             int       `json:"width,omitempty" help:"Width of video, in pixels." example:"1280"`
	Height            int       `json:"height,omitempty" help:"Height of video, in pixels." example:"720"`
	PixelFormat       string    `json:"pixel_format,omitempty" help:"Pixel format of video." example:"yuv420p"`
	Hardware          string    `json:"hardware,omitempty" help:"The type of device which the frames of video are on, when they're not in memory. The pixel format is the device's for the pixels." example:"vaapi"`
	SampleAspectRatio string    `json:"sample_aspect_ratio,omitempty" help:"Width of a pixel over its height, when it's known." example:"1/1"`
	FrameRate         string    `json:"frame_rate,omitempty" help:"Frames a second, for video to a target, when it's known." example:"25/1"`
	ColorSpace        string    `json:"color_space,omitempty" help:"Color space of video, when it's known." example:"bt709"`
	ColorRange        string    `json:"color_range,omitempty" help:"Color range of video, when it's known." example:"tv"`
	ColorPrimaries    string    `json:"color_primaries,omitempty" help:"Color primaries of video, for a target, when they're known." example:"bt709"`
	ColorTransfer     string    `json:"color_transfer,omitempty" help:"Color transfer of video, for a target, when it's known." example:"bt709"`
	ChromaLocation    string    `json:"chroma_location,omitempty" help:"Where the chroma samples of video are, for a target, when it's known." example:"left"`
	MasteringDisplay  string    `json:"mastering_display,omitempty" help:"The display which HDR10 video was made on, for a target, when it's known." example:"G(8500,39850)B(6550,2300)R(35400,14600)WP(15635,16450)L(10000000,50)"`
	ContentLight      string    `json:"content_light_level,omitempty" help:"The most light of HDR10 video, of a pixel and of a frame on average, for a target, when it's known." example:"1000,400"`
	SampleRate        int       `json:"sample_rate,omitempty" help:"Samples a second, for audio." example:"48000"`
	SampleFormat      string    `json:"sample_format,omitempty" help:"Sample format of audio." example:"fltp"`
	ChannelLayout     string    `json:"channel_layout,omitempty" help:"Channel layout of audio." example:"stereo"`
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (v Validation) String() string {
	return types.Stringify(v)
}

func (p Problem) String() string {
	if p.Node == "" {
		return p.Message
	}
	return p.Node + ": " + p.Message
}

func (p TargetProfile) String() string {
	return types.Stringify(p)
}

func (f Format) String() string {
	return types.Stringify(f)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Err returns the problems as an error, or nil when there are none
func (v *Validation) Err() error {
	var result error
	for _, problem := range v.Problems {
		result = errors.Join(result, gomedia.ErrBadParameter.With(problem.String()))
	}
	return result
}

// Add adds a problem with a node, or with the graph when the name is empty
func (v *Validation) Add(node, message string) {
	v.Problems = append(v.Problems, Problem{Node: node, Message: message})
}
