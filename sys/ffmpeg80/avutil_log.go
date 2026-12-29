package ffmpeg

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavutil
#include <stdatomic.h>
#include <stdlib.h>
#include <libavutil/avutil.h>
#define MAX_LOG_BUFFER 1024
#define MAX_LOG_PREFIX 256

extern void av_log_cb_(int capture, int level, char* prefix, char* message, void* userInfo);

// Whether messages are sent to the default callback, rather than Go's
static atomic_int av_log_default_ = 1;

// The capture of this thread's messages, or zero, and its level
static _Thread_local int av_log_capture_id_ = 0;
static _Thread_local int av_log_capture_level_ = 0;

// Whether this thread's messages which aren't captured are dropped
static _Thread_local int av_log_capture_drop_ = 0;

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
	int capture = 0;
	int tint_level = level;
	if (level >= 0) {
		level &= 0xff; // Without a colour, as av_log_default_callback
	}
	if (av_log_capture_id_ != 0 && level <= av_log_capture_level_) {
		capture = av_log_capture_id_;
	} else if (av_log_capture_id_ != 0 && av_log_capture_drop_) {
		return;
	} else if (atomic_load(&av_log_default_)) {
		av_log_default_callback(userInfo, tint_level, fmt, args);
		return;
	} else if (level > av_log_get_level()) {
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
		av_log_cb_(capture, level, prefix, message, userInfo);
	}
	if (message != buf) {
		free(message);
	}
}

static void av_log_set_callback_(int def) {
	// true if the default callback should be called
	atomic_store(&av_log_default_, def);
	av_log_set_callback(av_log_cb);
}

// av_log_capture_ sets this thread's capture, or none when it's zero, and
// returns the one it replaces
static int av_log_capture_(int id, int* level, int* drop) {
	int prev_id = av_log_capture_id_, prev_level = av_log_capture_level_, prev_drop = av_log_capture_drop_;
	if (id != 0) {
		av_log_set_callback(av_log_cb);
	}
	av_log_capture_id_ = id;
	av_log_capture_level_ = *level;
	av_log_capture_drop_ = *drop;
	*level = prev_level;
	*drop = prev_drop;
	return prev_id;
}

static void av_log_(void* class, int level, const char* fmt) {
	av_log(class, level, "%s", fmt);
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type AVLogFunc func(level AVLog, message string, userInfo any)

// AVLogLine is a line which was logged
type AVLogLine struct {
	Level   AVLog
	Message string         // Without its prefix or newline
	Context unsafe.Pointer // The context which logged it, which may be freed, or nil
}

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

// logCapture is the lines of AVUtil_log_capture, which one thread adds to
type logCapture struct {
	lines []AVLogLine
	parts map[uintptr]*logLine
}

var (
	cbLog   atomic.Pointer[AVLogFunc] // Set and read from any thread
	logMu   sync.Mutex
	logPart = map[uintptr]*logLine{} // Each context's line, until it ends

	logCaptures  sync.Map // Each *logCapture, by its id
	logCaptureId atomic.Int32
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

// AVUtil_log_capture calls a function, and returns the lines which are logged
// at a level, or which are more severe, by the thread it runs on. These aren't
// sent to the callback, or printed, and are returned whatever the log level
// is. What other threads log, including any which FFmpeg starts for the
// function, isn't affected.
func AVUtil_log_capture(level AVLog, fn func()) []AVLogLine {
	return avutil_log_capture(level, false, fn)
}

// AVUtil_log_capture_only is AVUtil_log_capture, except that what the thread
// logs which is less severe is dropped, before it's formatted
func AVUtil_log_capture_only(level AVLog, fn func()) []AVLogLine {
	return avutil_log_capture(level, true, fn)
}

func avutil_log_capture(level AVLog, drop bool, fn func()) []AVLogLine {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	id := logCaptureId.Add(1)
	capture := &logCapture{parts: make(map[uintptr]*logLine)}
	logCaptures.Store(id, capture)
	defer logCaptures.Delete(id)

	// Restore the capture it's in, if there's one
	cLevel, cDrop := C.int(level), C.int(0)
	if drop {
		cDrop = 1
	}
	prev := C.av_log_capture_(C.int(id), &cLevel, &cDrop)
	func() {
		defer func() { C.av_log_capture_(prev, &cLevel, &cDrop) }()
		fn()
	}()

	// Lines which didn't end
	for context, line := range capture.parts {
		capture.add(line, *(*unsafe.Pointer)(unsafe.Pointer(&context)))
	}
	return capture.lines
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func (c *logCapture) add(line *logLine, context unsafe.Pointer) {
	c.lines = append(c.lines, AVLogLine{Level: line.level, Message: strings.TrimSpace(line.text.String()), Context: context})
}

//export av_log_cb_
func av_log_cb_(id, level C.int, prefix, message *C.char, userInfo unsafe.Pointer) {
	if id != 0 {
		if capture, ok := logCaptures.Load(int32(id)); ok {
			capture := capture.(*logCapture)
			for _, line := range joinLog(capture.parts, AVLog(level), "", C.GoString(message), userInfo) {
				capture.add(line, userInfo)
			}
		}
		return
	}

	cb := cbLog.Load()
	if cb == nil {
		return
	}
	logMu.Lock()
	ended := joinLog(logPart, AVLog(level), C.GoString(prefix), C.GoString(message), userInfo)
	logMu.Unlock()

	// Call the callback outside the lock, so it can log
	for _, line := range ended {
		(*cb)(line.level, line.text.String(), userInfo)
	}
}

// joinLog joins the parts of each context's line, and splits a message's
// lines: each line which ends is returned, with its prefix, and the rest is
// held in parts
func joinLog(parts map[uintptr]*logLine, level AVLog, start, text string, userInfo unsafe.Pointer) []*logLine {
	var ended []*logLine
	key := uintptr(userInfo)
	line := parts[key]
	for text != "" {
		if line == nil {
			line = &logLine{level: level}
			line.text.WriteString(start)
		}
		line.level = min(line.level, level) // The most severe of its parts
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
		parts[key] = line
	} else {
		delete(parts, key)
	}
	return ended
}
