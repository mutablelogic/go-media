package ffmpeg

import (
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

type AVFilterCmdFlag C.int

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	AVFILTER_CMD_FLAG_NONE AVFilterCmdFlag = 0
	AVFILTER_CMD_FLAG_ONE  AVFilterCmdFlag = C.AVFILTER_CMD_FLAG_ONE  // Stop once a filter understood the command
	AVFILTER_CMD_FLAG_FAST AVFilterCmdFlag = C.AVFILTER_CMD_FLAG_FAST // Only execute the command when it's fast
)

// The size of the buffer for a command's response
const cCmdBufSize = 4096

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Send a command to the filters in a graph which match the target, which is
// "all", or the name of a filter in the graph, or of the filter it's made from.
// The command is one of the filter's own, or an option which has
// AV_OPT_FLAG_RUNTIME_PARAM, with its value as the argument. Returns the
// response, which is empty for most commands, and is truncated at 4095 bytes.
// Returns an AVError which IsENOSYS when no filter matches, or the command
// isn't one of the filter's.
func AVFilterGraph_send_command(graph *AVFilterGraph, target, cmd, arg string, flags AVFilterCmdFlag) (string, error) {
	cTarget, cCmd, cArg := C.CString(target), C.CString(cmd), C.CString(arg)
	defer C.free(unsafe.Pointer(cTarget))
	defer C.free(unsafe.Pointer(cCmd))
	defer C.free(unsafe.Pointer(cArg))

	var buf [cCmdBufSize]C.char
	if ret := C.avfilter_graph_send_command((*C.AVFilterGraph)(graph), cTarget, cCmd, cArg, &buf[0], cCmdBufSize, C.int(flags)); ret < 0 {
		return "", AVError(ret)
	}
	return C.GoString(&buf[0]), nil
}

// Queue a command for the filters in a graph which match the target, as for
// AVFilterGraph_send_command, which is executed when a frame reaches the
// filter with a timestamp, in seconds, of at least ts. There's no response,
// and no error when the command isn't one of the filter's.
func AVFilterGraph_queue_command(graph *AVFilterGraph, target, cmd, arg string, flags AVFilterCmdFlag, ts float64) error {
	cTarget, cCmd, cArg := C.CString(target), C.CString(cmd), C.CString(arg)
	defer C.free(unsafe.Pointer(cTarget))
	defer C.free(unsafe.Pointer(cCmd))
	defer C.free(unsafe.Pointer(cArg))

	if ret := C.avfilter_graph_queue_command((*C.AVFilterGraph)(graph), cTarget, cCmd, cArg, C.int(flags), C.double(ts)); ret < 0 {
		return AVError(ret)
	}
	return nil
}
