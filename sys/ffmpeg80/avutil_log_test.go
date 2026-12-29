package ffmpeg

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"unsafe"

	// Package imports
	"github.com/stretchr/testify/assert"
)

////////////////////////////////////////////////////////////////////////////////
// TEST STRING OUTPUT

func Test_avutil_log_string(t *testing.T) {
	assert := assert.New(t)

	tests := []struct {
		level    AVLog
		expected string
	}{
		{AV_LOG_QUIET, "QUIET"},
		{AV_LOG_PANIC, "PANIC"},
		{AV_LOG_FATAL, "FATAL"},
		{AV_LOG_ERROR, "ERROR"},
		{AV_LOG_WARNING, "WARN"},
		{AV_LOG_INFO, "INFO"},
		{AV_LOG_VERBOSE, "VERBOSE"},
		{AV_LOG_DEBUG, "DEBUG"},
		{AV_LOG_TRACE, "TRACE"},
	}

	for _, tc := range tests {
		str := tc.level.String()
		assert.Equal(tc.expected, str)
		t.Logf("Log level %v: %q", tc.level, str)
	}
}

func Test_avutil_log_string_invalid(t *testing.T) {
	assert := assert.New(t)

	// Test with invalid log level value
	invalidLevel := AVLog(999)
	str := invalidLevel.String()
	assert.NotEmpty(str)
	assert.Contains(str, "AVLog")
	assert.Contains(str, "999")
	t.Logf("Invalid log level string: %q", str)
}

////////////////////////////////////////////////////////////////////////////////
// TEST JSON MARSHALING

func Test_avutil_log_json_marshaling(t *testing.T) {
	assert := assert.New(t)

	tests := []struct {
		level    AVLog
		expected string
	}{
		{AV_LOG_QUIET, `"QUIET"`},
		{AV_LOG_PANIC, `"PANIC"`},
		{AV_LOG_FATAL, `"FATAL"`},
		{AV_LOG_ERROR, `"ERROR"`},
		{AV_LOG_WARNING, `"WARN"`},
		{AV_LOG_INFO, `"INFO"`},
		{AV_LOG_VERBOSE, `"VERBOSE"`},
		{AV_LOG_DEBUG, `"DEBUG"`},
		{AV_LOG_TRACE, `"TRACE"`},
	}

	for _, tc := range tests {
		jsonBytes, err := json.Marshal(tc.level)
		assert.NoError(err)
		assert.Equal(tc.expected, string(jsonBytes))
		t.Logf("Log level %v marshals to: %s", tc.level, string(jsonBytes))
	}
}

func Test_avutil_log_json_in_struct(t *testing.T) {
	assert := assert.New(t)

	type LogEntry struct {
		Level   AVLog  `json:"level"`
		Message string `json:"message"`
	}

	entry := LogEntry{
		Level:   AV_LOG_ERROR,
		Message: "Test error message",
	}

	jsonBytes, err := json.Marshal(entry)
	assert.NoError(err)
	expected := `{"level":"ERROR","message":"Test error message"}`
	assert.Equal(expected, string(jsonBytes))
	t.Logf("Log entry JSON: %s", string(jsonBytes))
}

////////////////////////////////////////////////////////////////////////////////
// TEST LOG LEVEL GET/SET

func Test_avutil_log_level_operations(t *testing.T) {
	assert := assert.New(t)

	// Save original level to restore later
	originalLevel := AVUtil_log_get_level()
	defer AVUtil_log_set_level(originalLevel)

	levels := []AVLog{
		AV_LOG_QUIET,
		AV_LOG_PANIC,
		AV_LOG_FATAL,
		AV_LOG_ERROR,
		AV_LOG_WARNING,
		AV_LOG_INFO,
		AV_LOG_VERBOSE,
		AV_LOG_DEBUG,
		AV_LOG_TRACE,
	}

	for _, level := range levels {
		AVUtil_log_set_level(level)
		retrievedLevel := AVUtil_log_get_level()
		assert.Equal(level, retrievedLevel)
		t.Logf("Set log level to %s (%d), retrieved: %s (%d)", level, level, retrievedLevel, retrievedLevel)
	}
}

////////////////////////////////////////////////////////////////////////////////
// TEST LOGGING BASIC

func Test_avutil_log_basic(t *testing.T) {
	assert := assert.New(t)

	// Save and restore original level
	originalLevel := AVUtil_log_get_level()
	defer AVUtil_log_set_level(originalLevel)

	// Set log level to TRACE to see all messages
	AVUtil_log_set_level(AV_LOG_TRACE)
	assert.Equal(AV_LOG_TRACE, AVUtil_log_get_level())

	// Log messages at different levels
	AVUtil_log(nil, AV_LOG_TRACE, "This is a trace message\n")
	AVUtil_log(nil, AV_LOG_DEBUG, "This is a debug message\n")
	AVUtil_log(nil, AV_LOG_VERBOSE, "This is a verbose message\n")
	AVUtil_log(nil, AV_LOG_INFO, "This is an info message\n")
	AVUtil_log(nil, AV_LOG_WARNING, "This is a warning message\n")
	AVUtil_log(nil, AV_LOG_ERROR, "This is an error message\n")
	AVUtil_log(nil, AV_LOG_FATAL, "This is a fatal message\n")
	AVUtil_log(nil, AV_LOG_PANIC, "This is a panic message\n")

	t.Log("All log messages sent successfully")
}

func Test_avutil_log_with_formatting(t *testing.T) {
	// Save and restore original level
	originalLevel := AVUtil_log_get_level()
	defer AVUtil_log_set_level(originalLevel)

	AVUtil_log_set_level(AV_LOG_INFO)

	// Test formatted messages
	AVUtil_log(nil, AV_LOG_INFO, "Integer: %d\n", 42)
	AVUtil_log(nil, AV_LOG_INFO, "String: %s\n", "hello")
	AVUtil_log(nil, AV_LOG_INFO, "Float: %.2f\n", 3.14159)
	AVUtil_log(nil, AV_LOG_INFO, "Multiple: %s %d %.2f\n", "test", 123, 45.67)

	t.Log("Formatted log messages sent successfully")
}

////////////////////////////////////////////////////////////////////////////////
// TEST LOG CALLBACK

func Test_avutil_log_callback(t *testing.T) {
	// Save and restore original level and callback
	originalLevel := AVUtil_log_get_level()
	defer AVUtil_log_set_level(originalLevel)
	defer AVUtil_log_set_callback(nil) // Restore default callback

	// Set log level to ERROR
	AVUtil_log_set_level(AV_LOG_ERROR)

	// Track received messages
	var receivedMessages []string
	var mu sync.Mutex

	// Set custom log callback
	AVUtil_log_set_callback(func(level AVLog, message string, userInfo any) {
		mu.Lock()
		defer mu.Unlock()
		receivedMessages = append(receivedMessages, message)
		t.Logf("Callback received - Level=%v, Message=%q, userInfo=%v", level, strings.TrimSpace(message), userInfo)
	})

	// These should NOT trigger callback (below ERROR level)
	AVUtil_log(nil, AV_LOG_TRACE, "Trace message\n")
	AVUtil_log(nil, AV_LOG_DEBUG, "Debug message\n")
	AVUtil_log(nil, AV_LOG_VERBOSE, "Verbose message\n")
	AVUtil_log(nil, AV_LOG_INFO, "Info message\n")
	AVUtil_log(nil, AV_LOG_WARNING, "Warning message\n")

	// These SHOULD trigger callback (ERROR level and above)
	AVUtil_log(nil, AV_LOG_ERROR, "Error message\n")
	AVUtil_log(nil, AV_LOG_FATAL, "Fatal message\n")
	AVUtil_log(nil, AV_LOG_PANIC, "Panic message\n")

	mu.Lock()
	messageCount := len(receivedMessages)
	mu.Unlock()

	// We should have received 3 messages (ERROR, FATAL, PANIC)
	if messageCount != 3 {
		t.Errorf("Expected 3 messages at ERROR level and above, got %d", messageCount)
	}

	mu.Lock()
	for i, msg := range receivedMessages {
		t.Logf("Message %d: %q", i+1, strings.TrimSpace(msg))
	}
	mu.Unlock()
}

func Test_avutil_log_callback_reset(t *testing.T) {
	assert := assert.New(t)

	// Save original level
	originalLevel := AVUtil_log_get_level()
	defer AVUtil_log_set_level(originalLevel)

	AVUtil_log_set_level(AV_LOG_INFO)

	callbackCalled := false

	// Set callback
	AVUtil_log_set_callback(func(level AVLog, message string, userInfo any) {
		callbackCalled = true
	})

	// Log a message - callback should be called
	AVUtil_log(nil, AV_LOG_INFO, "Test message with callback\n")
	assert.True(callbackCalled, "Callback should have been called")

	// Reset to default callback
	callbackCalled = false
	AVUtil_log_set_callback(nil)

	// Log another message - our callback should NOT be called
	AVUtil_log(nil, AV_LOG_INFO, "Test message without callback\n")
	assert.False(callbackCalled, "Callback should not be called after reset")
}

////////////////////////////////////////////////////////////////////////////////
// TEST LOG CONSTANTS ORDERING

func Test_avutil_log_constants_ordering(t *testing.T) {
	assert := assert.New(t)

	// Log levels should be ordered from least to most verbose
	// QUIET < PANIC < FATAL < ERROR < WARNING < INFO < VERBOSE < DEBUG < TRACE

	t.Logf("AV_LOG_QUIET = %d", int(AV_LOG_QUIET))
	t.Logf("AV_LOG_PANIC = %d", int(AV_LOG_PANIC))
	t.Logf("AV_LOG_FATAL = %d", int(AV_LOG_FATAL))
	t.Logf("AV_LOG_ERROR = %d", int(AV_LOG_ERROR))
	t.Logf("AV_LOG_WARNING = %d", int(AV_LOG_WARNING))
	t.Logf("AV_LOG_INFO = %d", int(AV_LOG_INFO))
	t.Logf("AV_LOG_VERBOSE = %d", int(AV_LOG_VERBOSE))
	t.Logf("AV_LOG_DEBUG = %d", int(AV_LOG_DEBUG))
	t.Logf("AV_LOG_TRACE = %d", int(AV_LOG_TRACE))

	// Verify ordering (more negative/lower values = less verbose)
	assert.True(int(AV_LOG_QUIET) < int(AV_LOG_PANIC))
	assert.True(int(AV_LOG_PANIC) < int(AV_LOG_FATAL))
	assert.True(int(AV_LOG_FATAL) < int(AV_LOG_ERROR))
	assert.True(int(AV_LOG_ERROR) < int(AV_LOG_WARNING))
	assert.True(int(AV_LOG_WARNING) < int(AV_LOG_INFO))
	assert.True(int(AV_LOG_INFO) < int(AV_LOG_VERBOSE))
	assert.True(int(AV_LOG_VERBOSE) < int(AV_LOG_DEBUG))
	assert.True(int(AV_LOG_DEBUG) < int(AV_LOG_TRACE))
}

////////////////////////////////////////////////////////////////////////////////
// TEST LOG LEVEL FILTERING

func Test_avutil_log_level_filtering(t *testing.T) {
	assert := assert.New(t)

	// Save and restore
	originalLevel := AVUtil_log_get_level()
	defer AVUtil_log_set_level(originalLevel)
	defer AVUtil_log_set_callback(nil)

	testCases := []struct {
		setLevel      AVLog
		logLevel      AVLog
		shouldReceive bool
		description   string
	}{
		{AV_LOG_ERROR, AV_LOG_TRACE, false, "TRACE when level is ERROR"},
		{AV_LOG_ERROR, AV_LOG_DEBUG, false, "DEBUG when level is ERROR"},
		{AV_LOG_ERROR, AV_LOG_INFO, false, "INFO when level is ERROR"},
		{AV_LOG_ERROR, AV_LOG_WARNING, false, "WARNING when level is ERROR"},
		{AV_LOG_ERROR, AV_LOG_ERROR, true, "ERROR when level is ERROR"},
		{AV_LOG_ERROR, AV_LOG_FATAL, true, "FATAL when level is ERROR"},
		{AV_LOG_ERROR, AV_LOG_PANIC, true, "PANIC when level is ERROR"},
		{AV_LOG_INFO, AV_LOG_DEBUG, false, "DEBUG when level is INFO"},
		{AV_LOG_INFO, AV_LOG_INFO, true, "INFO when level is INFO"},
		{AV_LOG_INFO, AV_LOG_WARNING, true, "WARNING when level is INFO"},
		{AV_LOG_INFO, AV_LOG_ERROR, true, "ERROR when level is INFO"},
	}

	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			received := false

			AVUtil_log_set_level(tc.setLevel)
			AVUtil_log_set_callback(func(level AVLog, message string, userInfo any) {
				received = true
			})

			AVUtil_log(nil, tc.logLevel, "Test message\n")

			assert.Equal(tc.shouldReceive, received, "Message reception mismatch for %s", tc.description)
			t.Logf("Set level: %s, Log level: %s, Received: %v (expected: %v)",
				tc.setLevel, tc.logLevel, received, tc.shouldReceive)

			// Reset callback for next test
			AVUtil_log_set_callback(nil)
		})
	}
}

////////////////////////////////////////////////////////////////////////////////
// TEST LOG LINES

// logLines sets a callback which keeps the lines it's called with, and
// returns a function which returns them
func logLines(t *testing.T, level AVLog) func() []string {
	t.Helper()
	originalLevel := AVUtil_log_get_level()
	t.Cleanup(func() {
		AVUtil_log_set_callback(nil)
		AVUtil_log_set_level(originalLevel)
	})
	AVUtil_log_set_level(level)
	var mu sync.Mutex
	var lines []string
	AVUtil_log_set_callback(func(_ AVLog, message string, _ any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, message)
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(lines)
	}
}

// codecContext returns an encoder's context, to log as
func codecContext(t *testing.T) *AVCodecContext {
	t.Helper()
	codec := AVCodec_find_encoder_by_name("flac")
	if codec == nil {
		t.Skip("flac encoder not available")
	}
	ctx := AVCodec_alloc_context(codec)
	if ctx == nil {
		t.Fatal("AVCodec_alloc_context failed")
	}
	t.Cleanup(func() { AVCodec_free_context(ctx) })
	return ctx
}

func Test_avutil_log_callback_prefix(t *testing.T) {
	// A line is prefixed with the component which logged it
	lines := logLines(t, AV_LOG_INFO)
	ctx := codecContext(t)
	AVUtil_log((*AVClass)(unsafe.Pointer(ctx)), AV_LOG_INFO, "a message\n")
	got := lines()
	if assert.Len(t, got, 1) {
		assert.Regexp(t, `^\[flac @ (0x)?[0-9a-fA-F]+\] a message\n$`, got[0])
	}
}

func Test_avutil_log_callback_parts(t *testing.T) {
	// A line logged in parts is joined, with one prefix
	lines := logLines(t, AV_LOG_INFO)
	ctx := codecContext(t)
	class := (*AVClass)(unsafe.Pointer(ctx))
	AVUtil_log(class, AV_LOG_INFO, "one, ")
	AVUtil_log(nil, AV_LOG_INFO, "another line\n") // Another context's
	AVUtil_log(class, AV_LOG_INFO, "two, ")
	assert.Equal(t, []string{"another line\n"}, lines())
	AVUtil_log(class, AV_LOG_INFO, "three\n")
	got := lines()
	if assert.Len(t, got, 2) {
		assert.Regexp(t, `^\[flac @ (0x)?[0-9a-fA-F]+\] one, two, three\n$`, got[1])
	}
}

// logThreads logs each lines from threads at once, and returns the lines
func logThreads(threads, each int) []string {
	var wg sync.WaitGroup
	var lines []string
	for i := range threads {
		for j := range each {
			lines = append(lines, fmt.Sprintf("thread %d line %d %s\n", i, j, strings.Repeat("x", 500)))
		}
	}
	for i := range threads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			for j := range each {
				AVUtil_log(nil, AV_LOG_INFO, "%s", lines[i*each+j])
			}
		}()
	}
	wg.Wait()
	return lines
}

func Test_avutil_log_callback_concurrent(t *testing.T) {
	// Lines logged from threads at once are each received once, whole: a
	// line which another thread wrote over would be the other's
	lines := logLines(t, AV_LOG_INFO)
	want := logThreads(8, 200)
	got := lines()
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Fatalf("received %d lines, %d distinct, want %d distinct", len(got), len(slices.Compact(slices.Clone(got))), len(want))
	}
}

func Test_avutil_log_callback_set_concurrent(t *testing.T) {
	// Setting the callback while it's called is safe
	originalLevel := AVUtil_log_get_level()
	defer AVUtil_log_set_level(originalLevel)
	defer AVUtil_log_set_callback(nil)
	AVUtil_log_set_level(AV_LOG_INFO)
	done := make(chan struct{})
	go func() {
		defer close(done)
		logThreads(4, 100)
	}()
	for {
		select {
		case <-done:
			return
		default:
			AVUtil_log_set_callback(func(AVLog, string, any) {})
			AVUtil_log_set_callback(func(AVLog, string, any) {})
		}
	}
}

func Test_avutil_log_callback_long(t *testing.T) {
	// A line longer than the callback's buffer is whole, so ends
	lines := logLines(t, AV_LOG_INFO)
	long := strings.Repeat("x", 5000) + "\n"
	AVUtil_log(nil, AV_LOG_INFO, "%s", long)
	AVUtil_log(nil, AV_LOG_INFO, "next\n")
	assert.Equal(t, []string{long, "next\n"}, lines())
}

func Test_avutil_log_callback_newlines(t *testing.T) {
	// Each line in a message is its own, with its prefix, and a line which
	// is ended is sent at once
	lines := logLines(t, AV_LOG_INFO)
	ctx := codecContext(t)
	class := (*AVClass)(unsafe.Pointer(ctx))
	AVUtil_log(class, AV_LOG_INFO, "one\ntwo\nthr")
	got := lines()
	if assert.Len(t, got, 2) {
		assert.Regexp(t, `^\[flac @ (0x)?[0-9a-fA-F]+\] one\n$`, got[0])
		assert.Regexp(t, `^\[flac @ (0x)?[0-9a-fA-F]+\] two\n$`, got[1])
	}
	AVUtil_log(class, AV_LOG_INFO, "ee\n")
	got = lines()
	if assert.Len(t, got, 3) {
		assert.Regexp(t, `^\[flac @ (0x)?[0-9a-fA-F]+\] three\n$`, got[2])
	}
}

////////////////////////////////////////////////////////////////////////////////
// TEST LOG CAPTURE

func Test_avutil_log_capture(t *testing.T) {
	assert := assert.New(t)
	defer AVUtil_log_set_callback(nil)
	originalLevel := AVUtil_log_get_level()
	defer AVUtil_log_set_level(originalLevel)
	AVUtil_log_set_level(AV_LOG_INFO)

	var mu sync.Mutex
	var logged []string
	AVUtil_log_set_callback(func(_ AVLog, message string, _ any) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, message)
	})

	lines := AVUtil_log_capture(AV_LOG_ERROR, func() {
		AVUtil_log(nil, AV_LOG_ERROR, "one, ")
		AVUtil_log(nil, AV_LOG_ERROR, "which is joined\ntwo\n")
		AVUtil_log(nil, AV_LOG_WARNING, "warning\n")

		// Another capture, inside
		inner := AVUtil_log_capture(AV_LOG_WARNING, func() {
			AVUtil_log(nil, AV_LOG_WARNING, "inner\n")
		})
		assert.Equal([]AVLogLine{{Level: AV_LOG_WARNING, Message: "inner"}}, inner)

		// Another thread isn't captured
		done := make(chan struct{})
		go func() {
			defer close(done)
			AVUtil_log(nil, AV_LOG_ERROR, "other\n")
		}()
		<-done

		// Nor does the log level matter
		AVUtil_log_set_level(AV_LOG_QUIET)
		AVUtil_log(nil, AV_LOG_FATAL, "not ended")
		AVUtil_log_set_level(AV_LOG_INFO)
	})
	AVUtil_log(nil, AV_LOG_ERROR, "after\n")

	assert.Equal([]AVLogLine{
		{Level: AV_LOG_ERROR, Message: "one, which is joined"},
		{Level: AV_LOG_ERROR, Message: "two"},
		{Level: AV_LOG_FATAL, Message: "not ended"},
	}, lines)
	assert.Equal([]string{"warning\n", "other\n", "after\n"}, logged)
}

func Test_avutil_log_capture_concurrent(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 50 {
				want := fmt.Sprintf("%d-%d", i, j)
				lines := AVUtil_log_capture(AV_LOG_ERROR, func() {
					AVUtil_log(nil, AV_LOG_ERROR, "%s", want+"\n")
					runtime.Gosched()
				})
				if len(lines) != 1 || lines[0].Message != want {
					t.Errorf("got %v, want %q", lines, want)
				}
			}
		}()
	}
	wg.Wait()
}

func Test_avutil_log_capture_panic(t *testing.T) {
	assert.Panics(t, func() {
		AVUtil_log_capture(AV_LOG_ERROR, func() { panic("test") })
	})
	assert.Empty(t, AVUtil_log_capture(AV_LOG_ERROR, func() {}))
}

func Test_avutil_log_capture_only(t *testing.T) {
	var sent []string
	AVUtil_log_set_callback(func(_ AVLog, message string, _ any) { sent = append(sent, message) })
	defer AVUtil_log_set_callback(nil)
	lines := AVUtil_log_capture_only(AV_LOG_ERROR, func() {
		AVUtil_log(nil, AV_LOG_WARNING, "dropped\n")
		AVUtil_log(nil, AV_LOG_ERROR, "captured\n")

		// What's in it is as it is on its own
		AVUtil_log_capture(AV_LOG_ERROR, func() { AVUtil_log(nil, AV_LOG_WARNING, "inner\n") })
		AVUtil_log(nil, AV_LOG_WARNING, "dropped again\n")
	})
	AVUtil_log(nil, AV_LOG_WARNING, "after\n")
	if assert.Len(t, lines, 1) {
		assert.Equal(t, "captured", lines[0].Message)
	}
	assert.Equal(t, []string{"inner\n", "after\n"}, sent)
}
