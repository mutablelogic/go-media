package ffmpeg

import (
	"encoding/json"
	"fmt"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavfilter
#include <libavfilter/avfilter.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type AVFilterGraph C.AVFilterGraph

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (ctx *AVFilterGraph) MarshalJSON() ([]byte, error) {
	type j struct {
		Filters uint `json:"num_filters,omitempty"`
	}
	if ctx == nil {
		return json.Marshal(nil)
	}
	return json.Marshal(j{
		Filters: ctx.NumFilters(),
	})
}

func (ctx *AVFilterGraph) String() string {
	return marshalToString(ctx)
}

////////////////////////////////////////////////////////////////////////////////
// AVFilterGraph

func (ctx *AVFilterGraph) NumFilters() uint {
	if ctx == nil {
		return 0
	}
	return uint(ctx.nb_filters)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

func AVFilterGraph_alloc() *AVFilterGraph {
	return (*AVFilterGraph)(C.avfilter_graph_alloc())
}

func AVFilterGraph_free(graph *AVFilterGraph) {
	ctx := (*C.AVFilterGraph)(graph)
	C.avfilter_graph_free(&ctx)
}

// Check validity and configure all the links and formats in the graph.
func AVFilterGraph_config(graph *AVFilterGraph) error {
	if err := AVError(C.avfilter_graph_config((*C.AVFilterGraph)(graph), nil)); err != 0 {
		return fmt.Errorf("avfilter_graph_config: %w", err)
	}
	return nil
}

// Dump the graph out. The graph should be configured first with AVFilterGraph_config
// for a complete dump. Returns empty string if graph cannot be dumped or is nil.
func AVFilterGraph_dump(graph *AVFilterGraph) string {
	if graph == nil {
		return ""
	}

	// Dump the graph - this works even if not configured, but output may be incomplete
	cStr := C.avfilter_graph_dump((*C.AVFilterGraph)(graph), nil)
	if cStr == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cStr))

	// Return the string
	return C.GoString(cStr)
}

// Allocate a filter in the graph, without initializing it, so its options can be
// set first. It's initialized with AVFilterContext_init_str or
// AVFilterContext_init_dict, and freed with the graph. Returns nil if the filter
// is nil, or can't be allocated.
func AVFilterGraph_alloc_filter(graph *AVFilterGraph, filter *AVFilter, name string) *AVFilterContext {
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))
	return (*AVFilterContext)(C.avfilter_graph_alloc_filter((*C.AVFilterGraph)(graph), (*C.AVFilter)(filter), cName))
}

// Get a filter in the graph by its name, or nil if there's none.
func AVFilterGraph_get_filter(graph *AVFilterGraph, name string) *AVFilterContext {
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))
	return (*AVFilterContext)(C.avfilter_graph_get_filter((*C.AVFilterGraph)(graph), cName))
}

// Request a frame from the sink whose last frame is the oldest, which passes
// frames through the graph. The graph must be configured, with at least one sink.
// Returns an AVError which IsEAGAIN when a buffer source needs a frame, which is
// the one with the most failed requests: see AVBufferSrc_get_nb_failed_requests.
// Returns AVERROR_EOF when every sink has ended.
func AVFilterGraph_request_oldest(graph *AVFilterGraph) error {
	if ret := C.avfilter_graph_request_oldest((*C.AVFilterGraph)(graph)); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// Allocate and initialize a filter in a single step.
// The filter instance is created from the filter and inited with the parameter args.
func AVFilterGraph_create_filter(graph *AVFilterGraph, filter *AVFilter, name, args string) (*AVFilterContext, error) {
	var ctx *C.AVFilterContext
	graph_ctx := (*C.AVFilterGraph)(graph)
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))
	cArgs := C.CString(args)
	defer C.free(unsafe.Pointer(cArgs))
	if err := AVError(C.avfilter_graph_create_filter(&ctx, (*C.AVFilter)(filter), cName, cArgs, nil, graph_ctx)); err != 0 {
		return nil, fmt.Errorf("avfilter_graph_create_filter: %w", err)
	}
	return (*AVFilterContext)(ctx), nil
}

// Add a graph described by a string to a graph, returning inputs and outputs. Will return an error
// if not all inputs and outputs are specified. The inputs and outputs should be freed
// with AVFilterInOut_free() when no longer needed.
func AVFilterGraph_parse(graph *AVFilterGraph, filters string) ([]*AVFilterInOut, []*AVFilterInOut, error) {
	var ins, outs *AVFilterInOut

	// Allocate cstring for the filter spec
	cFilters := C.CString(filters)
	defer C.free(unsafe.Pointer(cFilters))

	// First attempt to parse the filter graph: returns any inputs and outputs
	if err := AVError(C.avfilter_graph_parse_ptr((*C.AVFilterGraph)(graph), cFilters, (**C.AVFilterInOut)(unsafe.Pointer(&ins)), (**C.AVFilterInOut)(unsafe.Pointer(&outs)), nil)); err != 0 {
		AVFilterInOut_free(ins)
		AVFilterInOut_free(outs)
		return nil, nil, fmt.Errorf("avfilter_graph_parse: %w", err)
	}

	// Return success
	return AVFilterInOut_list(ins), AVFilterInOut_list(outs), nil
}
