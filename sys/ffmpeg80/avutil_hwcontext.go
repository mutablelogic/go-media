package ffmpeg

import (
	"encoding/json"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavutil
#include <libavutil/hwcontext.h>
#include <libavutil/mem.h>
#include <stdlib.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	AVHWDeviceType             C.enum_AVHWDeviceType
	AVHWDeviceContext          C.AVHWDeviceContext
	AVHWFramesContext          C.AVHWFramesContext
	AVHWFramesConstraints      C.AVHWFramesConstraints
	AVHWFrameTransferDirection C.enum_AVHWFrameTransferDirection
	AVHWFrameMapFlag           C.int
)

////////////////////////////////////////////////////////////////////////////////
// CONSTANTS

const (
	AV_HWDEVICE_TYPE_NONE         AVHWDeviceType = C.AV_HWDEVICE_TYPE_NONE
	AV_HWDEVICE_TYPE_VDPAU        AVHWDeviceType = C.AV_HWDEVICE_TYPE_VDPAU
	AV_HWDEVICE_TYPE_CUDA         AVHWDeviceType = C.AV_HWDEVICE_TYPE_CUDA
	AV_HWDEVICE_TYPE_VAAPI        AVHWDeviceType = C.AV_HWDEVICE_TYPE_VAAPI
	AV_HWDEVICE_TYPE_DXVA2        AVHWDeviceType = C.AV_HWDEVICE_TYPE_DXVA2
	AV_HWDEVICE_TYPE_QSV          AVHWDeviceType = C.AV_HWDEVICE_TYPE_QSV
	AV_HWDEVICE_TYPE_VIDEOTOOLBOX AVHWDeviceType = C.AV_HWDEVICE_TYPE_VIDEOTOOLBOX
	AV_HWDEVICE_TYPE_D3D11VA      AVHWDeviceType = C.AV_HWDEVICE_TYPE_D3D11VA
	AV_HWDEVICE_TYPE_DRM          AVHWDeviceType = C.AV_HWDEVICE_TYPE_DRM
	AV_HWDEVICE_TYPE_OPENCL       AVHWDeviceType = C.AV_HWDEVICE_TYPE_OPENCL
	AV_HWDEVICE_TYPE_MEDIACODEC   AVHWDeviceType = C.AV_HWDEVICE_TYPE_MEDIACODEC
	AV_HWDEVICE_TYPE_VULKAN       AVHWDeviceType = C.AV_HWDEVICE_TYPE_VULKAN
	AV_HWDEVICE_TYPE_D3D12VA      AVHWDeviceType = C.AV_HWDEVICE_TYPE_D3D12VA
	AV_HWDEVICE_TYPE_AMF          AVHWDeviceType = C.AV_HWDEVICE_TYPE_AMF
	AV_HWDEVICE_TYPE_OHCODEC      AVHWDeviceType = C.AV_HWDEVICE_TYPE_OHCODEC
)

const (
	AV_HWFRAME_TRANSFER_DIRECTION_FROM AVHWFrameTransferDirection = C.AV_HWFRAME_TRANSFER_DIRECTION_FROM // From the device
	AV_HWFRAME_TRANSFER_DIRECTION_TO   AVHWFrameTransferDirection = C.AV_HWFRAME_TRANSFER_DIRECTION_TO   // To the device
)

const (
	AV_HWFRAME_MAP_READ      AVHWFrameMapFlag = C.AV_HWFRAME_MAP_READ      // The mapping is readable
	AV_HWFRAME_MAP_WRITE     AVHWFrameMapFlag = C.AV_HWFRAME_MAP_WRITE     // The mapping is writeable
	AV_HWFRAME_MAP_OVERWRITE AVHWFrameMapFlag = C.AV_HWFRAME_MAP_OVERWRITE // All of the frame will be written, so its data isn't loaded
	AV_HWFRAME_MAP_DIRECT    AVHWFrameMapFlag = C.AV_HWFRAME_MAP_DIRECT    // It's an error if mapping needs a copy
)

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (t AVHWDeviceType) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.String())
}

func (t AVHWDeviceType) String() string {
	if name := AVUtil_hwdevice_get_type_name(t); name != "" {
		return name
	}
	return "none"
}

////////////////////////////////////////////////////////////////////////////////
// BINDINGS - DEVICES

// AVUtil_hwdevice_iterate_types returns the device type after another which FFmpeg
// is built with, the first after AV_HWDEVICE_TYPE_NONE, or AV_HWDEVICE_TYPE_NONE
// after the last
func AVUtil_hwdevice_iterate_types(prev AVHWDeviceType) AVHWDeviceType {
	return AVHWDeviceType(C.av_hwdevice_iterate_types(C.enum_AVHWDeviceType(prev)))
}

// AVUtil_hwdevice_get_type_name returns the name of a device type, such as "cuda",
// or an empty string when there's no such type
func AVUtil_hwdevice_get_type_name(t AVHWDeviceType) string {
	return C.GoString(C.av_hwdevice_get_type_name(C.enum_AVHWDeviceType(t)))
}

// AVUtil_hwdevice_find_type_by_name returns the device type with a name, or
// AV_HWDEVICE_TYPE_NONE. FFmpeg may not be built with it.
func AVUtil_hwdevice_find_type_by_name(name string) AVHWDeviceType {
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))
	return AVHWDeviceType(C.av_hwdevice_find_type_by_name(cName))
}

// AVUtil_hwdevice_ctx_create opens a device, which is released with
// AVUtil_buffer_unref. The device is such as "/dev/dri/renderD128" or a GPU's
// index, or the default when it's empty. The options may be nil.
func AVUtil_hwdevice_ctx_create(t AVHWDeviceType, device string, options *AVDictionary) (*AVBufferRef, error) {
	var ref *C.AVBufferRef
	var cDevice *C.char
	if device != "" {
		cDevice = C.CString(device)
		defer C.free(unsafe.Pointer(cDevice))
	}
	var opts *C.struct_AVDictionary
	if options != nil {
		opts = options.ctx
	}
	if ret := C.av_hwdevice_ctx_create(&ref, C.enum_AVHWDeviceType(t), cDevice, opts, 0); ret < 0 {
		return nil, AVError(ret)
	}
	return (*AVBufferRef)(ref), nil
}

// AVUtil_hwdevice_ctx_create_derived opens a device of another type on the same
// hardware as an open device, which is released with AVUtil_buffer_unref. It
// returns the same device for the same type.
func AVUtil_hwdevice_ctx_create_derived(t AVHWDeviceType, device *AVBufferRef) (*AVBufferRef, error) {
	var ref *C.AVBufferRef
	if ret := C.av_hwdevice_ctx_create_derived(&ref, C.enum_AVHWDeviceType(t), (*C.AVBufferRef)(device), 0); ret < 0 {
		return nil, AVError(ret)
	}
	return (*AVBufferRef)(ref), nil
}

// AVUtil_hwdevice_ctx returns the device which a reference is to, which has to be
// from AVUtil_hwdevice_ctx_create or AVUtil_hwdevice_ctx_create_derived
func AVUtil_hwdevice_ctx(device *AVBufferRef) *AVHWDeviceContext {
	if device == nil {
		return nil
	}
	return (*AVHWDeviceContext)(unsafe.Pointer(device.data))
}

// AVUtil_hwdevice_get_hwframe_constraints returns the formats and sizes which a
// device's frames may have, or nil when they aren't known. They're freed with
// AVUtil_hwframe_constraints_free.
func AVUtil_hwdevice_get_hwframe_constraints(device *AVBufferRef) *AVHWFramesConstraints {
	return (*AVHWFramesConstraints)(C.av_hwdevice_get_hwframe_constraints((*C.AVBufferRef)(device), nil))
}

// AVUtil_hwframe_constraints_free frees constraints, which may be nil
func AVUtil_hwframe_constraints_free(constraints *AVHWFramesConstraints) {
	ptr := (*C.AVHWFramesConstraints)(constraints)
	C.av_hwframe_constraints_free(&ptr)
}

////////////////////////////////////////////////////////////////////////////////
// BINDINGS - FRAMES

// AVUtil_hwframe_ctx_alloc returns a pool of frames on a device, which is released
// with AVUtil_buffer_unref, or nil if there's no memory for it. Its formats and
// size are set with AVUtil_hwframe_ctx, before AVUtil_hwframe_ctx_init.
func AVUtil_hwframe_ctx_alloc(device *AVBufferRef) *AVBufferRef {
	return (*AVBufferRef)(C.av_hwframe_ctx_alloc((*C.AVBufferRef)(device)))
}

// AVUtil_hwframe_ctx_init makes a pool of frames ready for use
func AVUtil_hwframe_ctx_init(frames *AVBufferRef) error {
	if ret := C.av_hwframe_ctx_init((*C.AVBufferRef)(frames)); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// AVUtil_hwframe_ctx_create_derived returns a pool of the frames of another pool,
// mapped to a device, which is released with AVUtil_buffer_unref. The flags are for
// the mapping.
func AVUtil_hwframe_ctx_create_derived(format AVPixelFormat, device, frames *AVBufferRef, flags AVHWFrameMapFlag) (*AVBufferRef, error) {
	var ref *C.AVBufferRef
	if ret := C.av_hwframe_ctx_create_derived(&ref, C.enum_AVPixelFormat(format), (*C.AVBufferRef)(device), (*C.AVBufferRef)(frames), C.int(flags)); ret < 0 {
		return nil, AVError(ret)
	}
	return (*AVBufferRef)(ref), nil
}

// AVUtil_hwframe_ctx returns the pool of frames which a reference is to, which has
// to be from AVUtil_hwframe_ctx_alloc, or a frame, codec or filter
func AVUtil_hwframe_ctx(frames *AVBufferRef) *AVHWFramesContext {
	if frames == nil {
		return nil
	}
	return (*AVHWFramesContext)(unsafe.Pointer(frames.data))
}

// AVUtil_hwframe_get_buffer gives an empty frame a buffer from a pool of frames,
// and the pool's format and size
func AVUtil_hwframe_get_buffer(frames *AVBufferRef, frame *AVFrame) error {
	if ret := C.av_hwframe_get_buffer((*C.AVBufferRef)(frames), (*C.AVFrame)(frame), 0); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// AVUtil_hwframe_transfer_data copies a frame's data to or from a device, where one
// of the frames is. When dst is empty, it's given a buffer, in its format if that's
// set, or otherwise the first which the device can copy to. Only the data is copied:
// see AVUtil_frame_copy_props for the rest.
func AVUtil_hwframe_transfer_data(dst, src *AVFrame) error {
	if ret := C.av_hwframe_transfer_data((*C.AVFrame)(dst), (*C.AVFrame)(src), 0); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// AVUtil_hwframe_transfer_get_formats returns the formats in memory which frames can
// be copied from, or to, the best first
func AVUtil_hwframe_transfer_get_formats(frames *AVBufferRef, direction AVHWFrameTransferDirection) ([]AVPixelFormat, error) {
	var formats *C.enum_AVPixelFormat
	if ret := C.av_hwframe_transfer_get_formats((*C.AVBufferRef)(frames), C.enum_AVHWFrameTransferDirection(direction), &formats, 0); ret < 0 {
		return nil, AVError(ret)
	}
	defer C.av_free(unsafe.Pointer(formats))
	return hwPixelFormats(formats), nil
}

// AVUtil_hwframe_map maps a frame on a device to memory, or to another device, for as
// long as dst isn't unreferenced. The format of dst is what to map it to, and its
// hardware frames context when that's on a device.
func AVUtil_hwframe_map(dst, src *AVFrame, flags AVHWFrameMapFlag) error {
	if ret := C.av_hwframe_map((*C.AVFrame)(dst), (*C.AVFrame)(src), C.int(flags)); ret < 0 {
		return AVError(ret)
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// AVHWDeviceContext

// Type returns the type of the device
func (ctx *AVHWDeviceContext) Type() AVHWDeviceType {
	return AVHWDeviceType(ctx._type)
}

////////////////////////////////////////////////////////////////////////////////
// AVHWFramesContext

// Device returns the device the frames are on, which is owned by the frames
func (ctx *AVHWFramesContext) Device() *AVBufferRef {
	return (*AVBufferRef)(ctx.device_ref)
}

// Format returns the pixel format of the frames, which is a hardware one
func (ctx *AVHWFramesContext) Format() AVPixelFormat {
	return AVPixelFormat(ctx.format)
}

// SetFormat sets the pixel format of the frames, which has to be a hardware one
func (ctx *AVHWFramesContext) SetFormat(format AVPixelFormat) {
	ctx.format = C.enum_AVPixelFormat(format)
}

// SoftwareFormat returns the format of the data in the frames
func (ctx *AVHWFramesContext) SoftwareFormat() AVPixelFormat {
	return AVPixelFormat(ctx.sw_format)
}

// SetSoftwareFormat sets the format of the data in the frames
func (ctx *AVHWFramesContext) SetSoftwareFormat(format AVPixelFormat) {
	ctx.sw_format = C.enum_AVPixelFormat(format)
}

// Width returns the width of the frames
func (ctx *AVHWFramesContext) Width() int {
	return int(ctx.width)
}

// Height returns the height of the frames
func (ctx *AVHWFramesContext) Height() int {
	return int(ctx.height)
}

// SetSize sets the size of the frames
func (ctx *AVHWFramesContext) SetSize(width, height int) {
	ctx.width, ctx.height = C.int(width), C.int(height)
}

// InitialPoolSize returns the number of frames which are allocated to start with
func (ctx *AVHWFramesContext) InitialPoolSize() int {
	return int(ctx.initial_pool_size)
}

// SetInitialPoolSize sets the number of frames which are allocated to start with,
// which for some types of device is the most there can be
func (ctx *AVHWFramesContext) SetInitialPoolSize(size int) {
	ctx.initial_pool_size = C.int(size)
}

////////////////////////////////////////////////////////////////////////////////
// AVHWFramesConstraints

// Formats returns the hardware pixel formats of a device's frames
func (c *AVHWFramesConstraints) Formats() []AVPixelFormat {
	return hwPixelFormats(c.valid_hw_formats)
}

// SoftwareFormats returns the formats which the data in a device's frames may have,
// or nil when they aren't known
func (c *AVHWFramesConstraints) SoftwareFormats() []AVPixelFormat {
	return hwPixelFormats(c.valid_sw_formats)
}

// MinSize returns the smallest width and height of a device's frames, which are zero
// when they aren't known
func (c *AVHWFramesConstraints) MinSize() (int, int) {
	return int(c.min_width), int(c.min_height)
}

// MaxSize returns the largest width and height of a device's frames, which are
// math.MaxInt32 when they aren't known
func (c *AVHWFramesConstraints) MaxSize() (int, int) {
	return int(c.max_width), int(c.max_height)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// hwPixelFormats returns a list of pixel formats which ends with AV_PIX_FMT_NONE
func hwPixelFormats(formats *C.enum_AVPixelFormat) []AVPixelFormat {
	if formats == nil {
		return nil
	}
	var result []AVPixelFormat
	for ptr := unsafe.Pointer(formats); ; ptr = unsafe.Add(ptr, unsafe.Sizeof(*formats)) {
		format := AVPixelFormat(*(*C.enum_AVPixelFormat)(ptr))
		if format == AV_PIX_FMT_NONE {
			return result
		}
		result = append(result, format)
	}
}
