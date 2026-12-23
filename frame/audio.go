package frame

import (
	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// FromFloat32 copies samples into the frame, their channels interleaved, as
// packed 32-bit floats ("flt") at the sample rate, with the default layout
// for the number of channels. The frame is reallocated if its sample format,
// rate, layout or number of samples is different, and keeps its timebase
// and pts.
func (f *AudioFrame) FromFloat32(samples []float32, sampleRate, channels int) error {
	release, err := f.alloc(ff.AV_SAMPLE_FMT_FLT, len(samples), sampleRate, channels)
	if err != nil {
		return err
	}
	defer release()
	copy(f.Float32(0), samples)
	return nil
}

// FromInt16 copies samples into the frame, their channels interleaved, as
// packed signed 16-bit integers ("s16") at the sample rate, with the
// default layout for the number of channels. The frame is reallocated if
// its sample format, rate, layout or number of samples is different, and
// keeps its timebase and pts.
func (f *AudioFrame) FromInt16(samples []int16, sampleRate, channels int) error {
	release, err := f.alloc(ff.AV_SAMPLE_FMT_S16, len(samples), sampleRate, channels)
	if err != nil {
		return err
	}
	defer release()
	copy(f.Int16(0), samples)
	return nil
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// alloc makes the frame a writable packed frame of n samples, their channels
// interleaved, reallocating it if it's a different one. It returns a function
// which releases the frame's old buffer, which is kept until then, as the
// samples to copy may be the frame's own.
func (f *AudioFrame) alloc(format ff.AVSampleFormat, n, sampleRate, channels int) (func(), error) {
	switch {
	case sampleRate <= 0:
		return nil, gomedia.ErrBadParameter.Withf("sample rate %d", sampleRate)
	case channels <= 0:
		return nil, gomedia.ErrBadParameter.Withf("channels %d", channels)
	case n == 0:
		return nil, gomedia.ErrBadParameter.With("no samples")
	case n%channels != 0:
		return nil, gomedia.ErrBadParameter.Withf("%d samples aren't a whole number of frames of %d channels", n, channels)
	}
	release := func() {}

	var layout ff.AVChannelLayout
	ff.AVUtil_channel_layout_default(&layout, channels)
	defer ff.AVUtil_channel_layout_uninit(&layout)

	current := f.ChannelLayout()
	if f.SampleFormat() != format || f.SampleRate() != sampleRate || f.NumSamples() != n/channels || !ff.AVUtil_channel_layout_compare(&current, &layout) {
		// Keep the old buffer until the samples are copied
		if ff.AVUtil_frame_is_allocated(f.AVFrame) {
			old := ff.AVUtil_frame_alloc()
			if old == nil {
				return nil, gomedia.ErrInternalError.With("failed to allocate frame")
			}
			if err := ff.AVUtil_frame_ref(old, f.AVFrame); err != nil {
				ff.AVUtil_frame_free(old)
				return nil, err
			}
			release = func() { ff.AVUtil_frame_free(old) }
		}

		timebase, pts := f.TimeBase(), f.Pts()
		ff.AVUtil_frame_unref(f.AVFrame)
		f.SetSampleFormat(format)
		f.SetSampleRate(sampleRate)
		if err := f.SetChannelLayout(layout); err != nil {
			release()
			return nil, err
		}
		f.SetNumSamples(n / channels)
		if err := f.AllocateBuffers(); err != nil {
			release()
			return nil, err
		}
		f.SetTimeBase(timebase)
		f.SetPts(pts)
	} else if err := f.MakeWritable(); err != nil {
		return nil, err
	}
	return release, nil
}
