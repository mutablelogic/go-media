package player

import (
	"errors"
	"sync"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	sdl "github.com/mutablelogic/go-media/sys/sdl3"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// speaker plays sound with SDL, on the device which is the system's default
type speaker struct {
	mu     sync.Mutex
	spec   sdl.SDL_AudioSpec
	stream *sdl.SDL_AudioStream
	paused bool
	volume float32

	// Converts frames to the device's channels. Only used by the goroutine which adds
	// frames.
	ctx    *ff.SWRContext
	layout ff.AVChannelLayout
	from   string // the format which ctx converts
}

var _ device = (*speaker)(nil)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// open opens the device the first time, for sound of a sample rate. SDL converts the rate to the
// device's.
func (s *speaker) open(rate int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stream != nil {
		return nil
	} else if rate <= 0 {
		return gomedia.ErrBadParameter.With("the sound has no sample rate")
	}
	device, _, err := sdl.SDL_GetAudioDeviceFormat(sdl.SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK)
	if err != nil {
		return err
	}

	// Those for which SDL and FFmpeg have the same speakers. FFmpeg mixes the sound for
	// them.
	name, channels := "stereo", 2
	switch n := device.Channels; {
	case n == 1:
		name, channels = "mono", 1
	case n >= 8:
		name, channels = "7.1", 8
	case n >= 6:
		name, channels = "5.1", 6
	case n >= 4:
		name, channels = "quad", 4
	}

	// A local, as C isn't given a pointer into what has Go's pointers
	var layout ff.AVChannelLayout
	if err := ff.AVUtil_channel_layout_from_string(&layout, name); err != nil {
		return err
	}
	spec := sdl.SDL_AudioSpec{Format: sdl.SDL_AUDIO_F32, Channels: channels, Freq: rate}
	stream, err := sdl.SDL_OpenAudioDeviceStream(sdl.SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK, spec)
	if err != nil {
		return err
	}
	if err := sdl.SDL_SetAudioStreamGain(stream, s.volume); err != nil {
		sdl.SDL_DestroyAudioStream(stream)
		return err
	}
	s.layout, s.spec, s.stream, s.paused = layout, spec, stream, true
	return nil
}

// ready returns whether the device is open
func (s *speaker) ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stream != nil
}

// Close closes the device, once nothing else uses it
func (s *speaker) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stream != nil {
		sdl.SDL_DestroyAudioStream(s.stream)
		s.stream = nil
	}
	s.free()
}

func (s *speaker) free() {
	if s.ctx != nil {
		ff.SWResample_free(s.ctx)
		s.ctx, s.from = nil, ""
	}
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - DEVICE

func (s *speaker) Put(data []byte) error {
	return sdl.SDL_PutAudioStreamData(s.stream, data)
}

func (s *speaker) Queued() (time.Duration, error) {
	n, err := sdl.SDL_GetAudioStreamQueued(s.stream)
	return s.length(n / s.spec.FrameSize()), err
}

func (s *speaker) Clear() error {
	return sdl.SDL_ClearAudioStream(s.stream)
}

func (s *speaker) Pause(paused bool) (err error) {
	if paused == s.paused {
		return nil
	} else if paused {
		err = sdl.SDL_PauseAudioStreamDevice(s.stream)
	} else {
		err = sdl.SDL_ResumeAudioStreamDevice(s.stream)
	}
	if err == nil {
		s.paused = paused
	}
	return err
}

func (s *speaker) Silence(d time.Duration) []byte {
	return make([]byte, max(1, s.samples(d))*s.spec.FrameSize())
}

func (s *speaker) Trim(data []byte, d time.Duration) ([]byte, time.Duration) {
	n := min(s.samples(d), len(data)/s.spec.FrameSize())
	return data[n*s.spec.FrameSize():], s.length(n)
}

// setVolume sets the volume, now or when the device is opened
func (s *speaker) setVolume(volume float32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.volume = volume
	if s.stream == nil {
		return nil
	}
	return sdl.SDL_SetAudioStreamGain(s.stream, volume)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func (s *speaker) length(samples int) time.Duration {
	return time.Duration(samples) * time.Second / time.Duration(s.spec.Freq)
}

func (s *speaker) samples(d time.Duration) int {
	return int(d * time.Duration(s.spec.Freq) / time.Second)
}

// convert returns the samples of a frame, as the device takes them
func (s *speaker) convert(f *frame.AudioFrame) (data []byte, d time.Duration, err error) {
	layout := f.ChannelLayout()
	name, err := ff.AVUtil_channel_layout_describe(&layout)
	if err != nil {
		return nil, 0, err
	}
	from := name + "/" + ff.AVUtil_get_sample_fmt_name(f.SampleFormat()) + "/" + time.Duration(f.SampleRate()).String()
	if from != s.from {
		s.free()
		if s.ctx = ff.SWResample_alloc(); s.ctx == nil {
			return nil, 0, gomedia.ErrInternalError.With("failed to allocate a resampler")
		}
		s.from = from
	}
	dst, err := frame.NewAudioFrame(f.Stream())
	if err != nil {
		return nil, 0, err
	}
	defer dst.Close()
	dst.SetSampleFormat(ff.AV_SAMPLE_FMT_FLT)
	dst.SetSampleRate(s.spec.Freq)
	if err := dst.SetChannelLayout(s.layout); err != nil {
		return nil, 0, err
	}
	if err := ff.SWResample_convert_frame(s.ctx, f.AVFrame, dst.AVFrame); err != nil {
		s.free()
		return nil, 0, errors.Join(gomedia.ErrNotImplemented.Withf("can't convert %s sound", name), err)
	}
	n := dst.NumSamples()
	if n == 0 {
		return nil, 0, nil
	}
	data = make([]byte, n*s.spec.FrameSize())
	copy(data, dst.Bytes(0))
	return data, s.length(n), nil
}
