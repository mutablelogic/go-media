package ffmpeg

import (
	"encoding/json"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavfilter
#include <stdlib.h>
#include <libavfilter/avfilter.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type AVFilterContext C.AVFilterContext

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (ctx *AVFilterContext) MarshalJSON() ([]byte, error) {
	type j struct {
		Name    string    `json:"name"`
		Filter  *AVFilter `json:"filter"`
		Inputs  uint      `json:"num_inputs,omitempty"`
		Outputs uint      `json:"num_outputs,omitempty"`
	}
	if ctx == nil {
		return json.Marshal(nil)
	}
	return json.Marshal(j{
		Name:    ctx.Name(),
		Filter:  ctx.Filter(),
		Inputs:  ctx.NumInputs(),
		Outputs: ctx.NumOutputs(),
	})
}

func (ctx *AVFilterContext) String() string {
	return marshalToString(ctx)
}

////////////////////////////////////////////////////////////////////////////////
// AVFilterContext

func (c *AVFilterContext) Name() string {
	return C.GoString(c.name)
}

func (c *AVFilterContext) Filter() *AVFilter {
	return (*AVFilter)(c.filter)
}

func (c *AVFilterContext) NumInputs() uint {
	return uint(c.nb_inputs)
}

func (c *AVFilterContext) NumOutputs() uint {
	return uint(c.nb_outputs)
}

// HWDeviceContext returns the device which the filter uses, or nil. It's owned by the
// filter.
func (c *AVFilterContext) HWDeviceContext() *AVBufferRef {
	return (*AVBufferRef)(c.hw_device_ctx)
}

// SetHWDeviceContext sets the device which the filter uses, or none when it's nil,
// before the filter is initialized. The filter has its own reference to it. It's for
// filters with AVFILTER_FLAG_HWDEVICE, such as hwupload.
func (c *AVFilterContext) SetHWDeviceContext(device *AVBufferRef) error {
	return hwSetRef(&c.hw_device_ctx, device)
}

// Initialize a filter allocated with AVFilterGraph_alloc_filter, with options as
// text, as in "640:-2:flags=bicubic". Options may also be set before it, with
// AVUtil_opt_set and AV_OPT_SEARCH_CHILDREN, as plain values.
func AVFilterContext_init_str(ctx *AVFilterContext, args string) error {
	cArgs := C.CString(args)
	defer C.free(unsafe.Pointer(cArgs))
	if ret := C.avfilter_init_str((*C.AVFilterContext)(ctx), cArgs); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// Initialize a filter allocated with AVFilterGraph_alloc_filter, with options from
// a dictionary, which may be nil. On return, the dictionary has the options which
// the filter doesn't have.
func AVFilterContext_init_dict(ctx *AVFilterContext, options *AVDictionary) error {
	var opts **C.struct_AVDictionary
	if options != nil {
		opts = &options.ctx
	}
	if ret := C.avfilter_init_dict((*C.AVFilterContext)(ctx), opts); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// Link two filters together.
func AVFilterContext_link(src *AVFilterContext, srcpad uint, dst *AVFilterContext, dstpad uint) error {
	if ret := C.avfilter_link(
		(*C.AVFilterContext)(src), C.uint(srcpad),
		(*C.AVFilterContext)(dst), C.uint(dstpad),
	); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// Free a filter context. This will also remove the filter from the graph's list of filters.
func AVFilterContext_free(ctx *AVFilterContext) {
	C.avfilter_free((*C.AVFilterContext)(ctx))
}
