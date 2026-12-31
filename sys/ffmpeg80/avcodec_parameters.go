package ffmpeg

import (
	"encoding/json"
	"errors"
	"math"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavcodec libavutil
#include <libavcodec/avcodec.h>
#include <errno.h>
#include <libavutil/display.h>
#include <libavutil/mem.h>
#include <libavutil/opt.h>
#include <string.h>

// display_rotation returns the rotation of the display matrix in the side
// data of codec parameters, in degrees counterclockwise, and sets ok when
// there is one
static double display_rotation(const AVCodecParameters *par, int *ok) {
	const AVPacketSideData *sd = av_packet_side_data_get(par->coded_side_data, par->nb_coded_side_data, AV_PKT_DATA_DISPLAYMATRIX);
	*ok = sd != NULL && sd->size >= 9 * sizeof(int32_t);
	return *ok ? av_display_rotation_get((const int32_t *)sd->data) : 0;
}

// display_matrix copies the display matrix in the side data of codec
// parameters, and returns zero when there's none
static int display_matrix(const AVCodecParameters *par, int32_t *matrix) {
	const AVPacketSideData *sd = av_packet_side_data_get(par->coded_side_data, par->nb_coded_side_data, AV_PKT_DATA_DISPLAYMATRIX);
	if (sd == NULL || sd->size < 9 * sizeof(int32_t)) {
		return 0;
	}
	memcpy(matrix, sd->data, 9 * sizeof(int32_t));
	return 1;
}

// set_extradata replaces the extra data of codec parameters with a copy, which
// has the padding FFmpeg needs
static int set_extradata(AVCodecParameters *par, const void *data, int size) {
	uint8_t *copy = NULL;
	if (size > 0) {
		if ((copy = av_mallocz((size_t)size + AV_INPUT_BUFFER_PADDING_SIZE)) == NULL) {
			return AVERROR(ENOMEM);
		}
		memcpy(copy, data, size);
	}
	av_freep(&par->extradata);
	par->extradata = copy;
	par->extradata_size = size;
	return 0;
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// MEMORY MANAGEMENT

// Allocate a new AVCodecParameters and set its fields to default values.
func AVCodec_parameters_alloc() *AVCodecParameters {
	return (*AVCodecParameters)(C.avcodec_parameters_alloc())
}

// Free an AVCodecParameters instance and everything associated with it.
func AVCodec_parameters_free(par *AVCodecParameters) {
	C.avcodec_parameters_free((**C.struct_AVCodecParameters)(unsafe.Pointer(&par)))
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (ctx AVCodecParameters) MarshalJSON() ([]byte, error) {

	type jsonAVCodecParametersAudio struct {
		SampleFormat  AVSampleFormat  `json:"sample_format"`
		SampleRate    int             `json:"sample_rate"`
		ChannelLayout AVChannelLayout `json:"channel_layout"`
		FrameSize     int             `json:"frame_size,omitempty"`
	}

	type jsonAVCodecParameterVideo struct {
		PixelFormat       AVPixelFormat `json:"pixel_format"`
		Width             int           `json:"width"`
		Height            int           `json:"height"`
		SampleAspectRatio AVRational    `json:"sample_aspect_ratio,omitempty"`
	}

	type jsonAVCodecParameters struct {
		CodecType AVMediaType `json:"codec_type"`
		CodecID   AVCodecID   `json:"codec_id,omitempty"`
		CodecTag  uint32      `json:"codec_tag,omitempty"`
		BitRate   int64       `json:"bit_rate,omitempty"`
		*jsonAVCodecParametersAudio
		*jsonAVCodecParameterVideo
	}

	par := jsonAVCodecParameters{
		CodecType: AVMediaType(ctx.codec_type),
		CodecID:   AVCodecID(ctx.codec_id),
		CodecTag:  uint32(ctx.codec_tag),
		BitRate:   int64(ctx.bit_rate),
	}
	switch ctx.CodecType() {
	case AVMEDIA_TYPE_AUDIO:
		par.jsonAVCodecParametersAudio = &jsonAVCodecParametersAudio{
			SampleFormat:  AVSampleFormat(ctx.format),
			SampleRate:    int(ctx.sample_rate),
			ChannelLayout: AVChannelLayout(ctx.ch_layout),
			FrameSize:     int(ctx.frame_size),
		}
	case AVMEDIA_TYPE_VIDEO:
		par.jsonAVCodecParameterVideo = &jsonAVCodecParameterVideo{
			PixelFormat:       AVPixelFormat(ctx.format),
			Width:             int(ctx.width),
			Height:            int(ctx.height),
			SampleAspectRatio: AVRational(ctx.sample_aspect_ratio),
		}
	}

	return json.Marshal(par)
}

// UnmarshalJSON implements the json.Unmarshaler interface, reconstructing
// ctx from the shape produced by MarshalJSON. String identifiers (codec
// type/ID, sample/pixel format, channel layout) are resolved back to their
// ffmpeg enum values via the corresponding lookup functions/UnmarshalJSON
// implementations - encoding/json auto-allocates whichever of the embedded
// audio/video pointer structs has matching keys present, mirroring
// MarshalJSON's own type-switch.
func (ctx *AVCodecParameters) UnmarshalJSON(data []byte) error {
	// encoding/json refuses to auto-allocate an embedded pointer field
	// whose element type is unexported (even a local, function-scoped
	// type) when unmarshaling - "cannot set embedded pointer to
	// unexported struct". MarshalJSON's lowercase locals never hit this
	// since marshaling only reads, never allocates, so these need
	// capitalized names purely to satisfy that check.
	type JSONAVCodecParametersAudio struct {
		SampleFormat  AVSampleFormat  `json:"sample_format"`
		SampleRate    int             `json:"sample_rate"`
		ChannelLayout AVChannelLayout `json:"channel_layout"`
		FrameSize     int             `json:"frame_size,omitempty"`
	}

	type JSONAVCodecParameterVideo struct {
		PixelFormat       AVPixelFormat `json:"pixel_format"`
		Width             int           `json:"width"`
		Height            int           `json:"height"`
		SampleAspectRatio AVRational    `json:"sample_aspect_ratio,omitempty"`
	}

	type jsonAVCodecParameters struct {
		CodecType AVMediaType `json:"codec_type"`
		CodecID   AVCodecID   `json:"codec_id,omitempty"`
		CodecTag  uint32      `json:"codec_tag,omitempty"`
		BitRate   int64       `json:"bit_rate,omitempty"`
		*JSONAVCodecParametersAudio
		*JSONAVCodecParameterVideo
	}

	var par jsonAVCodecParameters
	if err := json.Unmarshal(data, &par); err != nil {
		return err
	}

	ctx.SetCodecType(par.CodecType)
	ctx.SetCodecID(par.CodecID)
	ctx.SetCodecTag(par.CodecTag)
	ctx.SetBitRate(par.BitRate)

	if par.JSONAVCodecParametersAudio != nil {
		ctx.SetSampleFormat(par.SampleFormat)
		ctx.SetSampleRate(par.SampleRate)
		if par.ChannelLayout.NumChannels() > 0 {
			if err := ctx.SetChannelLayout(par.ChannelLayout); err != nil {
				return err
			}
		}
		ctx.SetFrameSize(par.FrameSize)
	}
	if par.JSONAVCodecParameterVideo != nil {
		ctx.SetPixelFormat(par.PixelFormat)
		ctx.SetWidth(par.Width)
		ctx.SetHeight(par.Height)
		ctx.SetSampleAspectRatio(par.SampleAspectRatio)
	}

	return nil
}

func (ctx *AVCodecParameters) String() string {
	return marshalToString(ctx)
}

////////////////////////////////////////////////////////////////////////////////
// PARAMETERS

func (ctx *AVCodecParameters) CodecType() AVMediaType {
	return AVMediaType(ctx.codec_type)
}

func (ctx *AVCodecParameters) SetCodecType(t AVMediaType) {
	ctx.codec_type = C.enum_AVMediaType(t)
}

func (ctx *AVCodecParameters) CodecID() AVCodecID {
	return AVCodecID(ctx.codec_id)
}

func (ctx *AVCodecParameters) SetCodecID(id AVCodecID) {
	ctx.codec_id = C.enum_AVCodecID(id)
}

func (ctx *AVCodecParameters) CodecTag() uint32 {
	return uint32(ctx.codec_tag)
}

func (ctx *AVCodecParameters) SetCodecTag(tag uint32) {
	ctx.codec_tag = C.uint32_t(tag)
}

// AV_PROFILE_UNKNOWN indicates no specific codec profile is requested; the
// encoder picks its own default. AVCodec_parameters_alloc sets it, but a
// zero-valued AVCodecParameters has a profile of 0, which is a real one for some
// codecs (e.g. AAC's FF_PROFILE_AAC_MAIN).
const AV_PROFILE_UNKNOWN = -99

func (ctx *AVCodecParameters) Profile() int {
	return int(ctx.profile)
}

func (ctx *AVCodecParameters) SetProfile(profile int) {
	ctx.profile = C.int(profile)
}

// Audio and Video
func (ctx *AVCodecParameters) Format() int {
	return int(ctx.format)
}

// Audio and Video
func (ctx *AVCodecParameters) BitRate() int64 {
	return int64(ctx.bit_rate)
}

func (ctx *AVCodecParameters) SetBitRate(rate int64) {
	ctx.bit_rate = C.int64_t(rate)
}

// Audio
func (ctx *AVCodecParameters) SampleFormat() AVSampleFormat {
	if AVMediaType(ctx.codec_type) == AVMEDIA_TYPE_AUDIO {
		return AVSampleFormat(ctx.format)
	} else {
		return AV_SAMPLE_FMT_NONE
	}
}

func (ctx *AVCodecParameters) SetSampleFormat(format AVSampleFormat) {
	ctx.format = C.int(format)
}

// Audio
func (ctx *AVCodecParameters) SampleRate() int {
	return int(ctx.sample_rate)
}

func (ctx *AVCodecParameters) SetSampleRate(rate int) {
	ctx.sample_rate = C.int(rate)
}

// Audio
func (ctx *AVCodecParameters) ChannelLayout() AVChannelLayout {
	return AVChannelLayout(ctx.ch_layout)
}

// UninitChannelLayout frees the channel layout, which then has no channels
func (ctx *AVCodecParameters) UninitChannelLayout() {
	C.av_channel_layout_uninit((*C.struct_AVChannelLayout)(&ctx.ch_layout))
}

func (ctx *AVCodecParameters) SetChannelLayout(layout AVChannelLayout) error {
	if !AVUtil_channel_layout_check(&layout) {
		return errors.New("invalid channel layout")
	}
	// Copy the new layout first to avoid leaving struct in invalid state on error
	var temp C.struct_AVChannelLayout
	if ret := AVError(C.av_channel_layout_copy(&temp, (*C.struct_AVChannelLayout)(&layout))); ret != 0 {
		return ret
	}
	// Now free the existing layout and replace it
	C.av_channel_layout_uninit((*C.struct_AVChannelLayout)(&ctx.ch_layout))
	ctx.ch_layout = temp
	return nil
}

// Audio
func (ctx *AVCodecParameters) FrameSize() int {
	return int(ctx.frame_size)
}

func (ctx *AVCodecParameters) SetFrameSize(size int) {
	ctx.frame_size = C.int(size)
}

// Video
func (ctx *AVCodecParameters) PixelFormat() AVPixelFormat {
	if AVMediaType(ctx.codec_type) == AVMEDIA_TYPE_VIDEO {
		return AVPixelFormat(ctx.format)
	} else {
		return AV_PIX_FMT_NONE
	}
}

func (ctx *AVCodecParameters) SetPixelFormat(format AVPixelFormat) {
	ctx.format = C.int(format)
}

// Video
// DisplayRotation returns the rotation of the display matrix of the
// parameters, such as of a video recorded by a phone held upright, in
// degrees counterclockwise, from -180 to 180, as FFmpeg returns it, or false
// when they have none
func (ctx *AVCodecParameters) DisplayRotation() (float64, bool) {
	var ok C.int
	rotation := float64(C.display_rotation((*C.AVCodecParameters)(ctx), &ok))
	return rotation, ok != 0 && !math.IsNaN(rotation)
}

// DisplayMatrix returns the display matrix of the parameters, which is 3x3, by
// row, and transforms a decoded picture to be displayed, or false when they
// have none
func (ctx *AVCodecParameters) DisplayMatrix() ([9]int32, bool) {
	var matrix [9]int32
	ok := C.display_matrix((*C.AVCodecParameters)(ctx), (*C.int32_t)(unsafe.Pointer(&matrix[0])))
	return matrix, ok != 0
}

func (ctx *AVCodecParameters) SampleAspectRatio() AVRational {
	return AVRational(ctx.sample_aspect_ratio)
}

func (ctx *AVCodecParameters) SetSampleAspectRatio(aspect AVRational) {
	ctx.sample_aspect_ratio = C.AVRational(aspect)
}

// Video
func (ctx *AVCodecParameters) Width() int {
	return int(ctx.width)
}

func (ctx *AVCodecParameters) SetWidth(width int) {
	ctx.width = C.int(width)
}

// Video
func (ctx *AVCodecParameters) Height() int {
	return int(ctx.height)
}

func (ctx *AVCodecParameters) SetHeight(height int) {
	ctx.height = C.int(height)
}

// Video only
func (ctx *AVCodecParameters) ColorSpace() AVColorSpace {
	return AVColorSpace(ctx.color_space)
}

// Video only
func (ctx *AVCodecParameters) ColorRange() AVColorRange {
	return AVColorRange(ctx.color_range)
}

// Video only
func (ctx *AVCodecParameters) ColorPrimaries() AVColorPrimaries {
	return AVColorPrimaries(ctx.color_primaries)
}

// Video only
func (ctx *AVCodecParameters) ColorTransfer() AVColorTransferCharacteristic {
	return AVColorTransferCharacteristic(ctx.color_trc)
}

// Video only
func (ctx *AVCodecParameters) SetColorSpace(space AVColorSpace) {
	ctx.color_space = C.enum_AVColorSpace(space)
}

// Video only
func (ctx *AVCodecParameters) SetColorRange(color_range AVColorRange) {
	ctx.color_range = C.enum_AVColorRange(color_range)
}

// Video only
func (ctx *AVCodecParameters) SetColorPrimaries(primaries AVColorPrimaries) {
	ctx.color_primaries = C.enum_AVColorPrimaries(primaries)
}

// Video only
func (ctx *AVCodecParameters) SetColorTransfer(transfer AVColorTransferCharacteristic) {
	ctx.color_trc = C.enum_AVColorTransferCharacteristic(transfer)
}

// Video only: where chroma samples are
func (ctx *AVCodecParameters) ChromaLocation() AVChromaLocation {
	return AVChromaLocation(ctx.chroma_location)
}

// Video only: where chroma samples are
func (ctx *AVCodecParameters) SetChromaLocation(location AVChromaLocation) {
	ctx.chroma_location = C.enum_AVChromaLocation(location)
}

// ExtraData returns a copy of the extra data, such as a codec's headers or the contents
// of an attachment, or nil when there is none
func (ctx *AVCodecParameters) ExtraData() []byte {
	if ctx.extradata == nil || ctx.extradata_size <= 0 {
		return nil
	}
	return C.GoBytes(unsafe.Pointer(ctx.extradata), ctx.extradata_size)
}

// SetExtraData replaces the extra data, such as a codec's headers or the contents
// of an attachment, with a copy
func (ctx *AVCodecParameters) SetExtraData(data []byte) error {
	if len(data) > math.MaxInt32-int(C.AV_INPUT_BUFFER_PADDING_SIZE) {
		return errors.New("the extra data is too large")
	}
	var ptr unsafe.Pointer
	if len(data) > 0 {
		ptr = unsafe.Pointer(&data[0])
	}
	if ret := C.set_extradata((*C.AVCodecParameters)(ctx), ptr, C.int(len(data))); ret < 0 {
		return AVError(ret)
	}
	return nil
}
