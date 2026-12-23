package ffmpeg

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavutil
#include <stdlib.h>
#include <libavutil/avutil.h>
#define MAX_LOG_BUFFER 1024
#define MAX_LOG_PREFIX 256

extern void av_log_cb_(int level, char* prefix, char* message, void* userInfo);

// av_log_prefix_ formats the prefix of a line which the context logs, such
// as "[mp3 @ 0x...] ", with its parent's, as the default callback does
static void av_log_prefix_(char* prefix, int size, void* userInfo, int level, const char* fmt, ...) {
	va_list args;
	int print_prefix = 1;
	va_start(args, fmt);
	av_log_format_line2(userInfo, level, fmt, args, prefix, size, &print_prefix);
	va_end(args);
}

// av_log_cb is called from any thread, at once, so formats on its stack,
// or the heap for a message which doesn't fit. It sends the message, which
// may be part of a line, or more than one, and the prefix of the context's
// lines, to Go, which joins the parts and splits the lines.
static void av_log_cb(void* userInfo, int level, const char* fmt, va_list args) {
	char prefix[MAX_LOG_PREFIX];
	char buf[MAX_LOG_BUFFER];
	char* message = buf;
	va_list copy;
	int n;
	if (level >= 0) {
		level &= 0xff; // Without a colour, as av_log_default_callback
	}
	if (level > av_log_get_level()) {
		return;
	}
	av_log_prefix_(prefix, sizeof(prefix), userInfo, level, "%s", "");
	va_copy(copy, args);
	n = vsnprintf(buf, sizeof(buf), fmt, args);
	if (n >= (int)sizeof(buf)) {
		// Format a long message whole, or it loses its end, and its newline
		message = malloc(n + 1);
		if (message != NULL) {
			vsnprintf(message, n + 1, fmt, copy);
		} else {
			message = buf;
			buf[sizeof(buf) - 2] = '\n'; // Truncated, but still a line
		}
	}
	va_end(copy);
	if (n >= 0) {
		av_log_cb_(level, prefix, message, userInfo);
	}
	if (message != buf) {
		free(message);
	}
}

static void av_log_set_callback_(int def) {
	// true if the default callback should be set
	if (def) {
		av_log_set_callback(av_log_default_callback);
	} else {
		av_log_set_callback(av_log_cb);
	}
}

static void av_log_(void* class, int level, const char* fmt) {
	av_log(class, level, "%s", fmt);
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type AVLogFunc func(level AVLog, message string, userInfo any)

type (
	AVLog   C.int
	AVClass C.struct_AVClass
)

////////////////////////////////////////////////////////////////////////////////
// CONSTANTS

const (
	AV_LOG_QUIET   AVLog = -8 // C.AV_LOG_QUIET
	AV_LOG_PANIC   AVLog = 0  // C.AV_LOG_PANIC
	AV_LOG_FATAL   AVLog = 8  // C.AV_LOG_FATAL
	AV_LOG_ERROR   AVLog = 16 // C.AV_LOG_ERROR
	AV_LOG_WARNING AVLog = 24 // C.AV_LOG_WARNING
	AV_LOG_INFO    AVLog = 32 // C.AV_LOG_INFO
	AV_LOG_VERBOSE AVLog = 40 // C.AV_LOG_VERBOSE
	AV_LOG_DEBUG   AVLog = 48 // C.AV_LOG_DEBUG
	AV_LOG_TRACE   AVLog = 56 // C.AV_LOG_TRACE
)

// maxLogLine is the most of a line which is held for its end, after which
// it's sent as it is
const maxLogLine = 4096

// logLine is a line being joined from its parts
type logLine struct {
	level AVLog
	text  strings.Builder
}

var (
	cbLog   atomic.Pointer[AVLogFunc] // Set and read from any thread
	logMu   sync.Mutex
	logPart = map[uintptr]*logLine{} // Each context's line, until it ends
)

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (v AVLog) String() string {
	switch v {
	case AV_LOG_QUIET:
		return "QUIET"
	case AV_LOG_PANIC:
		return "PANIC"
	case AV_LOG_FATAL:
		return "FATAL"
	case AV_LOG_ERROR:
		return "ERROR"
	case AV_LOG_WARNING:
		return "WARN"
	case AV_LOG_INFO:
		return "INFO"
	case AV_LOG_VERBOSE:
		return "VERBOSE"
	case AV_LOG_DEBUG:
		return "DEBUG"
	case AV_LOG_TRACE:
		return "TRACE"
	default:
		return fmt.Sprintf("[AVLog:%d]", v)
	}
}

// MarshalJSON implements the json.Marshaler interface
func (v AVLog) MarshalJSON() ([]byte, error) {
	return json.Marshal(v.String())
}

////////////////////////////////////////////////////////////////////////////////
// BINDINGS

func AVUtil_log_set_level(level AVLog) {
	C.av_log_set_level(C.int(level))
}

func AVUtil_log_get_level() AVLog {
	return AVLog(C.av_log_get_level())
}

// Send the specified message to the log if the level is less than or equal to the
// current av_log_level.
func AVUtil_log(class *AVClass, level AVLog, v string, args ...any) {
	cStr := C.CString(fmt.Sprintf(v, args...))
	defer C.free(unsafe.Pointer(cStr))
	C.av_log_(unsafe.Pointer(class), C.int(level), cStr)
}

// Set callback for logging. If cb is nil, the default callback will be set.
//
// The callback is called with each line, which FFmpeg may log in parts,
// once it's ended, or is long. A line is prefixed with the component
// which logged it, such as "[mp3 @ 0x...] ", as the default callback prints
// it, and ends with its newline. userInfo is the context which logged it,
// as an unsafe.Pointer, or nil. The callback is called from any thread,
// and at once from more than one.
func AVUtil_log_set_callback(cb AVLogFunc) {
	if cb == nil {
		C.av_log_set_callback_(1)
		cbLog.Store(nil)
	} else {
		cbLog.Store(&cb)
		C.av_log_set_callback_(0)
	}

	// Lines in parts are dropped
	logMu.Lock()
	clear(logPart)
	logMu.Unlock()
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

//export av_log_cb_
func av_log_cb_(level C.int, prefix, message *C.char, userInfo unsafe.Pointer) {
	cb := cbLog.Load()
	if cb == nil {
		return
	}
	text, start := C.GoString(message), C.GoString(prefix)

	// Join the parts of each context's line, and split the message's lines:
	// each line which ends is sent, with its prefix, and the rest is held
	var ended []*logLine
	logMu.Lock()
	key := uintptr(userInfo)
	line := logPart[key]
	for text != "" {
		if line == nil {
			line = &logLine{level: AVLog(level)}
			line.text.WriteString(start)
		}
		line.level = min(line.level, AVLog(level)) // The most severe of its parts
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			line.text.WriteString(text)
			if line.text.Len() >= maxLogLine {
				ended, line = append(ended, line), nil
			}
			break
		}
		line.text.WriteString(text[:i+1])
		text = text[i+1:]
		ended, line = append(ended, line), nil
	}
	if line != nil {
		logPart[key] = line
	} else {
		delete(logPart, key)
	}
	logMu.Unlock()

	// Call the callback outside the lock, so it can log
	for _, line := range ended {
		(*cb)(line.level, line.text.String(), userInfo)
	}
}
