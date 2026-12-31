package sdl

import (
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#include <SDL3/SDL.h>

static SDL_AudioDeviceID go_default_playback(void) {
	return SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK;
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	SDL_AudioStream   C.SDL_AudioStream
	SDL_AudioFormat   C.SDL_AudioFormat
	SDL_AudioDeviceID C.SDL_AudioDeviceID
)

// SDL_AudioSpec is the format of samples, whose channels are interleaved. SDL has one
// layout for each number of channels, with the order which FFmpeg has: mono, stereo, 2.1,
// quad, 4.1, 5.1, 6.1 and 7.1. Convert others first, such as 5.0 to 5.1, or their center
// is played by another speaker.
type SDL_AudioSpec struct {
	Format   SDL_AudioFormat
	Channels int
	Freq     int // Samples a second
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// The formats have the computer's own byte order
const (
	SDL_AUDIO_UNKNOWN SDL_AudioFormat = C.SDL_AUDIO_UNKNOWN
	SDL_AUDIO_U8      SDL_AudioFormat = C.SDL_AUDIO_U8
	SDL_AUDIO_S16     SDL_AudioFormat = C.SDL_AUDIO_S16
	SDL_AUDIO_S32     SDL_AudioFormat = C.SDL_AUDIO_S32
	SDL_AUDIO_F32     SDL_AudioFormat = C.SDL_AUDIO_F32
)

// SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK is the device the user has chosen, and moves to
// another when they do
var SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK = SDL_AudioDeviceID(C.go_default_playback())

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// FrameSize returns the bytes of a sample of every channel
func (s SDL_AudioSpec) FrameSize() int {
	return int(s.Format&C.SDL_AUDIO_MASK_BITSIZE) / 8 * s.Channels
}

// SDL_GetCurrentAudioDriver returns the name of the audio driver, such as "coreaudio",
// or empty when audio isn't started
func SDL_GetCurrentAudioDriver() string {
	return C.GoString(C.SDL_GetCurrentAudioDriver())
}

// SDL_GetAudioDeviceFormat returns the format of a device, and how many samples it takes
// at a time, which the queue of a stream goes down by
func SDL_GetAudioDeviceFormat(device SDL_AudioDeviceID) (SDL_AudioSpec, int, error) {
	var spec C.SDL_AudioSpec
	var frames C.int
	err := try(func() bool { return bool(C.SDL_GetAudioDeviceFormat(C.SDL_AudioDeviceID(device), &spec, &frames)) })
	return SDL_AudioSpec{SDL_AudioFormat(spec.format), int(spec.channels), int(spec.freq)}, int(frames), err
}

// SDL_OpenAudioDeviceStream opens a device, and a stream to it which converts from a
// format. It's paused until SDL_ResumeAudioStreamDevice.
func SDL_OpenAudioDeviceStream(device SDL_AudioDeviceID, spec SDL_AudioSpec) (*SDL_AudioStream, error) {
	cSpec := C.SDL_AudioSpec{C.SDL_AudioFormat(spec.Format), C.int(spec.Channels), C.int(spec.Freq)}
	var stream *C.SDL_AudioStream
	if err := try(func() bool {
		stream = C.SDL_OpenAudioDeviceStream(C.SDL_AudioDeviceID(device), &cSpec, nil, nil)
		return stream != nil
	}); err != nil {
		return nil, err
	}
	return (*SDL_AudioStream)(stream), nil
}

// SDL_DestroyAudioStream closes a stream and its device, without playing what's queued
func SDL_DestroyAudioStream(stream *SDL_AudioStream) {
	C.SDL_DestroyAudioStream((*C.SDL_AudioStream)(stream))
}

// SDL_SetAudioStreamFormat changes the format of what's queued next. The device's isn't
// changed.
func SDL_SetAudioStreamFormat(stream *SDL_AudioStream, spec SDL_AudioSpec) error {
	cSpec := C.SDL_AudioSpec{C.SDL_AudioFormat(spec.Format), C.int(spec.Channels), C.int(spec.Freq)}
	return try(func() bool {
		return bool(C.SDL_SetAudioStreamFormat((*C.SDL_AudioStream)(stream), &cSpec, nil))
	})
}

// SDL_PutAudioStreamData queues a copy of samples
func SDL_PutAudioStreamData(stream *SDL_AudioStream, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return try(func() bool {
		return bool(C.SDL_PutAudioStreamData((*C.SDL_AudioStream)(stream), unsafe.Pointer(&data[0]), C.int(len(data))))
	})
}

// SDL_GetAudioStreamQueued returns how many bytes haven't been taken by the device, in
// the format they were queued in
func SDL_GetAudioStreamQueued(stream *SDL_AudioStream) (int, error) {
	var n C.int
	err := try(func() bool {
		n = C.SDL_GetAudioStreamQueued((*C.SDL_AudioStream)(stream))
		return n >= 0
	})
	return max(0, int(n)), err
}

// SDL_FlushAudioStream says that no more is queued soon, so that all of it is played
func SDL_FlushAudioStream(stream *SDL_AudioStream) error {
	return try(func() bool { return bool(C.SDL_FlushAudioStream((*C.SDL_AudioStream)(stream))) })
}

// SDL_ClearAudioStream removes what's queued
func SDL_ClearAudioStream(stream *SDL_AudioStream) error {
	return try(func() bool { return bool(C.SDL_ClearAudioStream((*C.SDL_AudioStream)(stream))) })
}

func SDL_PauseAudioStreamDevice(stream *SDL_AudioStream) error {
	return try(func() bool { return bool(C.SDL_PauseAudioStreamDevice((*C.SDL_AudioStream)(stream))) })
}

func SDL_ResumeAudioStreamDevice(stream *SDL_AudioStream) error {
	return try(func() bool { return bool(C.SDL_ResumeAudioStreamDevice((*C.SDL_AudioStream)(stream))) })
}

func SDL_AudioStreamDevicePaused(stream *SDL_AudioStream) bool {
	return bool(C.SDL_AudioStreamDevicePaused((*C.SDL_AudioStream)(stream)))
}

// SDL_SetAudioStreamGain sets how loud a stream is: 0 is silent, and 1 is as it's stored
func SDL_SetAudioStreamGain(stream *SDL_AudioStream, gain float32) error {
	return try(func() bool {
		return bool(C.SDL_SetAudioStreamGain((*C.SDL_AudioStream)(stream), C.float(gain)))
	})
}

func SDL_GetAudioStreamGain(stream *SDL_AudioStream) (float32, error) {
	var gain C.float
	err := try(func() bool {
		gain = C.SDL_GetAudioStreamGain((*C.SDL_AudioStream)(stream))
		return gain >= 0
	})
	return float32(gain), err
}
