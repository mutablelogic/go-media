package ffmpeg

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavfilter
#include <libavfilter/avfilter.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

// AVFilterPad is an input or output of a filter
type AVFilterPad struct {
	Name string      `json:"name"`
	Type AVMediaType `json:"type"`
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (p AVFilterPad) String() string {
	return marshalToString(p)
}

////////////////////////////////////////////////////////////////////////////////
// AVFilter

// Return the input pads of a filter. A filter with AVFILTER_FLAG_DYNAMIC_INPUTS
// may have more, which depend on its options: see AVFilterContext.InputPads.
func (c *AVFilter) InputPads() []AVFilterPad {
	return avfilter_pads(c.inputs, C.avfilter_filter_pad_count((*C.AVFilter)(c), 0))
}

// Return the output pads of a filter. A filter with AVFILTER_FLAG_DYNAMIC_OUTPUTS
// may have more, which depend on its options: see AVFilterContext.OutputPads.
func (c *AVFilter) OutputPads() []AVFilterPad {
	return avfilter_pads(c.outputs, C.avfilter_filter_pad_count((*C.AVFilter)(c), 1))
}

////////////////////////////////////////////////////////////////////////////////
// AVFilterContext

// Return the input pads of a filter in a graph. The filter should be
// initialized, as its options may change how many it has.
func (c *AVFilterContext) InputPads() []AVFilterPad {
	return avfilter_pads(c.input_pads, c.nb_inputs)
}

// Return the output pads of a filter in a graph. The filter should be
// initialized, as its options may change how many it has.
func (c *AVFilterContext) OutputPads() []AVFilterPad {
	return avfilter_pads(c.output_pads, c.nb_outputs)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func avfilter_pads(pads *C.AVFilterPad, count C.uint) []AVFilterPad {
	if pads == nil {
		return nil
	}
	result := make([]AVFilterPad, 0, int(count))
	for i := C.int(0); i < C.int(count); i++ {
		result = append(result, AVFilterPad{
			Name: C.GoString(C.avfilter_pad_get_name(pads, i)),
			Type: AVMediaType(C.avfilter_pad_get_type(pads, i)),
		})
	}
	return result
}
