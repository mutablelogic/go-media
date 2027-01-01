package ffmpeg

import (
	"encoding/json"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavutil
#include <libavutil/avutil.h>
#include <libavutil/buffer.h>
#include <libavutil/frame.h>
#include <stdlib.h>
#include <string.h>

// frame_display_matrix copies the display matrix of a frame, and returns zero when
// it has none
static int frame_display_matrix(const AVFrame *frame, int32_t *matrix) {
	const AVFrameSideData *sd = av_frame_get_side_data(frame, AV_FRAME_DATA_DISPLAYMATRIX);
	if (sd == NULL || sd->size < 9 * sizeof(int32_t)) {
		return 0;
	}
	memcpy(matrix, sd->data, 9 * sizeof(int32_t));
	return 1;
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	AVFrame             C.struct_AVFrame
	AVFrameSideDataType C.enum_AVFrameSideDataType
)

////////////////////////////////////////////////////////////////////////////////
// CONSTANTS

const (
	AV_FRAME_DATA_DISPLAYMATRIX AVFrameSideDataType = C.AV_FRAME_DATA_DISPLAYMATRIX
)

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (ctx *AVFrame) MarshalJSON() ([]byte, error) {
	type jsonAVAudioFrame struct {
		SampleFormat   AVSampleFormat  `json:"sample_format"`
		NumSamples     int             `json:"num_samples"`
		SampleRate     int             `json:"sample_rate"`
		ChannelLayout  AVChannelLayout `json:"channel_layout,omitempty"`
		BytesPerSample int             `json:"bytes_per_sample,omitempty"`
	}

	type jsonAVVideoFrame struct {
		PixelFormat  AVPixelFormat `json:"pixel_format"`
		Width        int           `json:"width"`
		Height       int           `json:"height"`
		SampleAspect AVRational    `json:"sample_aspect_ratio,omitempty"`
		PictureType  AVPictureType `json:"picture_type,omitempty"`
		Stride       []int         `json:"plane_stride,omitempty"`
	}

	type jsonAVFrame struct {
		*jsonAVAudioFrame
		*jsonAVVideoFrame
		NumPlanes  int         `json:"num_planes,omitempty"`
		PlaneBytes []int       `json:"plane_bytes,omitempty"`
		Pts        AVTimestamp `json:"pts"`
		TimeBase   AVRational  `json:"time_base,omitempty"`
	}
	if ctx.sample_rate > 0 && ctx.SampleFormat() != AV_SAMPLE_FMT_NONE {
		// Audio
		return json.Marshal(jsonAVFrame{
			jsonAVAudioFrame: &jsonAVAudioFrame{
				NumSamples:     int(ctx.nb_samples),
				SampleFormat:   AVSampleFormat(ctx.format),
				SampleRate:     int(ctx.sample_rate),
				ChannelLayout:  AVChannelLayout(ctx.ch_layout),
				BytesPerSample: AVUtil_get_bytes_per_sample(AVSampleFormat(ctx.format)),
			},
			Pts:        AVTimestamp(ctx.pts),
			TimeBase:   AVRational(ctx.time_base),
			NumPlanes:  AVUtil_frame_get_num_planes(ctx),
			PlaneBytes: ctx.planesizes(),
		})
	} else if ctx.width != 0 && ctx.height != 0 && ctx.PixFmt() != AV_PIX_FMT_NONE {
		// Video
		return json.Marshal(jsonAVFrame{
			jsonAVVideoFrame: &jsonAVVideoFrame{
				PixelFormat:  AVPixelFormat(ctx.format),
				Width:        int(ctx.width),
				Height:       int(ctx.height),
				SampleAspect: AVRational(ctx.sample_aspect_ratio),
				PictureType:  AVPictureType(ctx.pict_type),
				Stride:       ctx.linesizes(),
			},
			Pts:        AVTimestamp(ctx.pts),
			TimeBase:   AVRational(ctx.time_base),
			NumPlanes:  AVUtil_frame_get_num_planes(ctx),
			PlaneBytes: ctx.planesizes(),
		})
	} else {
		// Other
		return json.Marshal(jsonAVFrame{
			Pts:        AVTimestamp(ctx.pts),
			TimeBase:   AVRational(ctx.time_base),
			NumPlanes:  AVUtil_frame_get_num_planes(ctx),
			PlaneBytes: ctx.planesizes(),
		})
	}
}

func (ctx *AVFrame) String() string {
	return marshalToString(ctx)
}

////////////////////////////////////////////////////////////////////////////////
// BINDINGS

// Allocate an AVFrame and set its fields to default values.
func AVUtil_frame_alloc() *AVFrame {
	return (*AVFrame)(C.av_frame_alloc())
}

// Free the frame and any dynamically allocated objects in it
func AVUtil_frame_free(frame *AVFrame) {
	if frame != nil {
		C.av_frame_free((**C.AVFrame)(unsafe.Pointer(&frame)))
	}
}

// Unreference all the buffers referenced by frame and reset the frame fields.
func AVUtil_frame_unref(frame *AVFrame) {
	C.av_frame_unref((*C.AVFrame)(frame))
}

// Allocate new buffer(s) for audio or video data.
// The following fields must be set on frame before calling this function:
// format, width and height for video,
// format, nb_samples and ch_layout for audio
func AVUtil_frame_get_buffer(frame *AVFrame, align bool) error {
	if ret := AVError(C.av_frame_get_buffer((*C.struct_AVFrame)(frame), boolToInt(align))); ret != 0 {
		return ret
	}
	return nil
}

func AVUtil_frame_is_allocated(frame *AVFrame) bool {
	return frame.data[0] != nil
}

// Ensure that the frame data is writable, avoiding data copy if possible.
// Do nothing if the frame is writable, allocate new buffers and copy the data if it is not.
// Non-refcounted frames behave as non-writable, i.e. a copy is always made.
func AVUtil_frame_make_writable(frame *AVFrame) error {
	if ret := AVError(C.av_frame_make_writable((*C.struct_AVFrame)(frame))); ret != 0 {
		return ret
	}
	return nil
}

// Return the number of planes in the frame data.
func AVUtil_frame_get_num_planes(frame *AVFrame) int {
	if frame.nb_samples > 0 {
		// Audio
		if AVUtil_sample_fmt_is_planar(AVSampleFormat(frame.format)) {
			return int(frame.ch_layout.nb_channels)
		} else {
			return 1
		}
	} else if frame.width != 0 && frame.height != 0 {
		// Video
		return AVUtil_pix_fmt_count_planes(AVPixelFormat(frame.format))
	}

	// Other
	return 0
}

// Set up dst as a new reference to the same data described by src, sharing
// its underlying buffer(s) (bumping their refcount) rather than copying -
// dst must already be allocated but not yet hold any buffers of its own.
func AVUtil_frame_ref(dst, src *AVFrame) error {
	if ret := AVError(C.av_frame_ref((*C.struct_AVFrame)(dst), (*C.struct_AVFrame)(src))); ret != 0 {
		return ret
	}
	return nil
}

// Copy frame data
func AVUtil_frame_copy(dst, src *AVFrame) error {
	if ret := AVError(C.av_frame_copy((*C.struct_AVFrame)(dst), (*C.struct_AVFrame)(src))); ret < 0 {
		return ret
	}
	return nil
}

// Copy only "metadata" fields from src to dst, those fields that do not affect the data layout in the buffers.
// E.g. pts, sample rate (for audio) or sample aspect ratio (for video), but not width/height or channel layout.
// Side data is also copied.
func AVUtil_frame_copy_props(dst, src *AVFrame) error {
	if ret := AVError(C.av_frame_copy_props((*C.struct_AVFrame)(dst), (*C.struct_AVFrame)(src))); ret != 0 {
		return ret
	}
	return nil
}

// AVUtil_frame_apply_cropping takes a video frame's cropping off its picture, by moving
// where its planes start, and sets the cropping to zero. Only what's cropped at the right
// and bottom is taken off a frame on a device.
func AVUtil_frame_apply_cropping(frame *AVFrame) error {
	if ret := C.av_frame_apply_cropping((*C.struct_AVFrame)(frame), C.AV_FRAME_CROP_UNALIGNED); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// AVUtil_frame_has_side_data returns whether a frame has side data of a type
func AVUtil_frame_has_side_data(frame *AVFrame, t AVFrameSideDataType) bool {
	return C.av_frame_get_side_data((*C.AVFrame)(frame), C.enum_AVFrameSideDataType(t)) != nil
}

// AVUtil_frame_display_matrix returns the display matrix of a frame, which is 3x3, by
// row, and transforms the picture to be displayed, or false when it has none
func AVUtil_frame_display_matrix(frame *AVFrame) ([9]int32, bool) {
	var matrix [9]int32
	ok := C.frame_display_matrix((*C.AVFrame)(frame), (*C.int32_t)(unsafe.Pointer(&matrix[0])))
	return matrix, ok != 0
}

// AVUtil_frame_remove_side_data removes the side data of a type from a frame,
// if it has any
func AVUtil_frame_remove_side_data(frame *AVFrame, t AVFrameSideDataType) {
	C.av_frame_remove_side_data((*C.AVFrame)(frame), C.enum_AVFrameSideDataType(t))
}

////////////////////////////////////////////////////////////////////////////////
// PROPERTIES

func (ctx *AVFrame) NumSamples() int {
	return int(ctx.nb_samples)
}

func (ctx *AVFrame) SetNumSamples(nb_samples int) {
	ctx.nb_samples = C.int(nb_samples)
}

func (ctx *AVFrame) SampleFormat() AVSampleFormat {
	return AVSampleFormat(ctx.format)
}

func (ctx *AVFrame) SetSampleFormat(format AVSampleFormat) {
	ctx.format = C.int(format)
}

func (ctx *AVFrame) SampleRate() int {
	return int(ctx.sample_rate)
}

func (ctx *AVFrame) SetSampleRate(sample_rate int) {
	ctx.sample_rate = C.int(sample_rate)
}

func (ctx *AVFrame) SampleAspectRatio() AVRational {
	return AVRational(ctx.sample_aspect_ratio)
}

func (ctx *AVFrame) SetSampleAspectRatio(aspect_ratio AVRational) {
	ctx.sample_aspect_ratio = C.struct_AVRational(aspect_ratio)
}

func (ctx *AVFrame) ChannelLayout() AVChannelLayout {
	return AVChannelLayout(ctx.ch_layout)
}

func (ctx *AVFrame) NumChannels() int {
	return int(ctx.ch_layout.nb_channels)
}

func (ctx *AVFrame) SetChannelLayout(src AVChannelLayout) error {
	// Copy the new layout first to avoid leaving struct in invalid state on error
	var temp C.struct_AVChannelLayout
	if ret := AVError(C.av_channel_layout_copy(&temp, (*C.struct_AVChannelLayout)(&src))); ret != 0 {
		return ret
	}
	// Now free the existing layout and replace it
	C.av_channel_layout_uninit((*C.struct_AVChannelLayout)(&ctx.ch_layout))
	ctx.ch_layout = temp
	return nil
}

func (ctx *AVFrame) Width() int {
	return int(ctx.width)
}

func (ctx *AVFrame) SetWidth(width int) {
	ctx.width = C.int(width)
}

func (ctx *AVFrame) Height() int {
	return int(ctx.height)
}

func (ctx *AVFrame) SetHeight(height int) {
	ctx.height = C.int(height)
}

func (ctx *AVFrame) Duration() int64 {
	return int64(ctx.duration)
}

func (ctx *AVFrame) SetDuration(duration int64) {
	ctx.duration = C.int64_t(duration)
}

func (ctx *AVFrame) PixFmt() AVPixelFormat {
	return AVPixelFormat(ctx.format)
}

func (ctx *AVFrame) SetPixFmt(format AVPixelFormat) {
	ctx.format = C.int(format)
}

func (ctx *AVFrame) Colorspace() AVColorSpace {
	return AVColorSpace(ctx.colorspace)
}

func (ctx *AVFrame) SetColorspace(colorspace AVColorSpace) {
	ctx.colorspace = C.enum_AVColorSpace(colorspace)
}

func (ctx *AVFrame) ColorRange() AVColorRange {
	return AVColorRange(ctx.color_range)
}

func (ctx *AVFrame) SetColorRange(color_range AVColorRange) {
	ctx.color_range = C.enum_AVColorRange(color_range)
}

func (ctx *AVFrame) ColorPrimaries() AVColorPrimaries {
	return AVColorPrimaries(ctx.color_primaries)
}

func (ctx *AVFrame) SetColorPrimaries(primaries AVColorPrimaries) {
	ctx.color_primaries = C.enum_AVColorPrimaries(primaries)
}

func (ctx *AVFrame) ColorTransfer() AVColorTransferCharacteristic {
	return AVColorTransferCharacteristic(ctx.color_trc)
}

func (ctx *AVFrame) SetColorTransfer(transfer AVColorTransferCharacteristic) {
	ctx.color_trc = C.enum_AVColorTransferCharacteristic(transfer)
}

func (ctx *AVFrame) ChromaLocation() AVChromaLocation {
	return AVChromaLocation(ctx.chroma_location)
}

func (ctx *AVFrame) SetChromaLocation(location AVChromaLocation) {
	ctx.chroma_location = C.enum_AVChromaLocation(location)
}

// Metadata returns the frame's tags, such as those which filters set, which are
// only valid while the frame has them
func (ctx *AVFrame) Metadata() *AVDictionary {
	return &AVDictionary{ctx.metadata}
}

func (ctx *AVFrame) Pts() int64 {
	return int64(ctx.pts)
}

func (ctx *AVFrame) SetPts(pts int64) {
	ctx.pts = C.int64_t(pts)
}

// PictType returns the type of picture a video frame was coded as
func (ctx *AVFrame) PictType() AVPictureType {
	return AVPictureType(ctx.pict_type)
}

// SetPictType sets the type of picture an encoder is to code the frame as, or
// AV_PICTURE_TYPE_NONE for it to choose
func (ctx *AVFrame) SetPictType(pictType AVPictureType) {
	ctx.pict_type = C.enum_AVPictureType(pictType)
}

// IsKeyFrame returns true if the frame is a keyframe, which can be decoded
// without the frames before it
func (ctx *AVFrame) IsKeyFrame() bool {
	return ctx.flags&C.AV_FRAME_FLAG_KEY != 0
}

// IsInterlaced returns true if the frame's lines are of two fields, each of its
// own time
func (ctx *AVFrame) IsInterlaced() bool {
	return ctx.flags&C.AV_FRAME_FLAG_INTERLACED != 0
}

// SetInterlaced sets whether the frame's lines are of two fields
func (ctx *AVFrame) SetInterlaced(interlaced bool) {
	if interlaced {
		ctx.flags |= C.AV_FRAME_FLAG_INTERLACED
	} else {
		ctx.flags &^= C.AV_FRAME_FLAG_INTERLACED
	}
}

// BestEffortTs returns the frame's timestamp as estimated by the decoder,
// in the frame's timebase, which is set when the pts isn't, or
// AV_NOPTS_VALUE if it's unknown
func (ctx *AVFrame) BestEffortTs() int64 {
	return int64(ctx.best_effort_timestamp)
}

func (ctx *AVFrame) SetBestEffortTs(ts int64) {
	ctx.best_effort_timestamp = C.int64_t(ts)
}

func (ctx *AVFrame) TimeBase() AVRational {
	return AVRational(ctx.time_base)
}

func (ctx *AVFrame) SetTimeBase(timeBase AVRational) {
	ctx.time_base = C.struct_AVRational(timeBase)
}

// Return stride of a plane for images, or plane size for audio.
func (ctx *AVFrame) Linesize(plane int) int {
	if plane < 0 || plane >= int(C.AV_NUM_DATA_POINTERS) {
		return 0
	}
	return int(ctx.linesize[plane])
}

// Crop returns how many pixels at each side of a video frame aren't part of its picture
func (ctx *AVFrame) Crop() (left, top, right, bottom int) {
	return int(ctx.crop_left), int(ctx.crop_top), int(ctx.crop_right), int(ctx.crop_bottom)
}

// SetCrop sets how many pixels at each side of a video frame aren't part of its picture
func (ctx *AVFrame) SetCrop(left, top, right, bottom int) {
	ctx.crop_left, ctx.crop_top = C.size_t(left), C.size_t(top)
	ctx.crop_right, ctx.crop_bottom = C.size_t(right), C.size_t(bottom)
}

// HWFramesContext returns the pool of frames which a frame on a device is from, or nil.
// It's owned by the frame.
func (ctx *AVFrame) HWFramesContext() *AVBufferRef {
	return (*AVBufferRef)(ctx.hw_frames_ctx)
}

// SetHWFramesContext sets the pool of frames which a frame on a device is from, or none
// when it's nil. The frame has its own reference to it.
func (ctx *AVFrame) SetHWFramesContext(frames *AVBufferRef) error {
	return hwSetRef(&ctx.hw_frames_ctx, frames)
}

// Return size of a plane in bytes, which is zero for a frame on a device, as its data
// isn't in memory
func (ctx *AVFrame) Planesize(plane int) int {
	if plane < 0 || plane >= int(C.AV_NUM_DATA_POINTERS) {
		return 0
	}
	if ctx.NumSamples() > 0 && ctx.SampleFormat() != AV_SAMPLE_FMT_NONE {
		// For audio: planar formats have one channel per plane, packed formats have all channels in one plane
		bytesPerSample := AVUtil_get_bytes_per_sample(AVSampleFormat(ctx.format))
		if AVUtil_sample_fmt_is_planar(AVSampleFormat(ctx.format)) {
			// Planar: each plane contains one channel
			return bytesPerSample * ctx.NumSamples()
		} else {
			// Packed: plane 0 contains all channels interleaved
			if plane == 0 {
				return bytesPerSample * ctx.NumSamples() * ctx.ChannelLayout().NumChannels()
			} else {
				return 0
			}
		}
	} else if ctx.Height() > 0 && ctx.PixFmt() != AV_PIX_FMT_NONE && !AVUtil_pix_fmt_is_hwaccel(ctx.PixFmt()) {
		h := ctx.Height()
		if plane == 1 || plane == 2 {
			if desc := AVUtil_get_pix_fmt_desc(ctx.PixFmt()); desc != nil {
				shift := desc.Log2ChromaH()
				h = (h + (1 << shift) - 1) >> shift
			}
		}
		return ctx.Linesize(plane) * h
	} else {
		return 0
	}
}

// Return all strides.
func (ctx *AVFrame) linesizes() []int {
	var linesizes []int

	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	for i := 0; i < AVUtil_frame_get_num_planes(ctx); i++ {
		linesizes = append(linesizes, ctx.Linesize(i))
	}
	return linesizes
}

// Return all planes sizes
func (ctx *AVFrame) planesizes() []int {
	var planesizes []int

	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	for i := 0; i < AVUtil_frame_get_num_planes(ctx); i++ {
		planesizes = append(planesizes, ctx.Planesize(i))
	}
	return planesizes
}

// Returns a plane as a byte array (same as uint8).
func (ctx *AVFrame) Bytes(plane int) []byte {
	return ctx.Uint8(plane)
}

// Returns a plane as a uint8 array.
func (ctx *AVFrame) Uint8(plane int) []uint8 {
	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	return cUint8Slice(unsafe.Pointer(ctx.data[plane]), C.int(ctx.Planesize(plane)))
}

// Returns a plane as a int8 array.
func (ctx *AVFrame) Int8(plane int) []int8 {
	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	return cInt8Slice(unsafe.Pointer(ctx.data[plane]), C.int(ctx.Planesize(plane)))
}

// Returns a plane as a uint16 array.
func (ctx *AVFrame) Uint16(plane int) []uint16 {
	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	return cUint16Slice(unsafe.Pointer(ctx.data[plane]), C.int(ctx.Planesize(plane)>>1))
}

// Returns a plane as a int16 array.
func (ctx *AVFrame) Int16(plane int) []int16 {
	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	return cInt16Slice(unsafe.Pointer(ctx.data[plane]), C.int(ctx.Planesize(plane)>>1))
}

// Returns a plane as a uint32 array.
func (ctx *AVFrame) Uint32(plane int) []uint32 {
	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	return cUint32Slice(unsafe.Pointer(ctx.data[plane]), C.int(ctx.Planesize(plane)>>2))
}

// Returns a plane as a int32 array.
func (ctx *AVFrame) Int32(plane int) []int32 {
	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	return cInt32Slice(unsafe.Pointer(ctx.data[plane]), C.int(ctx.Planesize(plane)>>2))
}

// Returns a plane as a float32 array.
func (ctx *AVFrame) Float32(plane int) []float32 {
	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	return cFloat32Slice(unsafe.Pointer(ctx.data[plane]), C.int(ctx.Planesize(plane)>>2))
}

// Returns a plane as a float64 array.
func (ctx *AVFrame) Float64(plane int) []float64 {
	if !AVUtil_frame_is_allocated(ctx) {
		return nil
	}
	return cFloat64Slice(unsafe.Pointer(ctx.data[plane]), C.int(ctx.Planesize(plane)>>3))
}

// Returns the data as a set of planes and strides
func (ctx *AVFrame) Data() ([][]byte, []int) {
	planes := make([][]byte, int(C.AV_NUM_DATA_POINTERS))
	strides := make([]int, int(C.AV_NUM_DATA_POINTERS))
	for i := 0; i < int(C.AV_NUM_DATA_POINTERS); i++ {
		planes[i] = ctx.Uint8(i)
		strides[i] = ctx.Linesize(i)
	}
	return planes, strides
}
