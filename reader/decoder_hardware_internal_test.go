package reader

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A stream which its device fails to decode is decoded in software instead, from its
// first packet. A decoder without the codec's headers is in place of the device's, as it
// rejects every packet.
func Test_DecoderHardware_Fallback(t *testing.T) {
	r, err := Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	defer r.Close()
	stream, exists := r.BestStream(profile.Video)
	require.True(t, exists)

	decode := func(limit int, fails bool, opts ...DecoderOpt) (times []time.Duration, d *Decoder, err error) {
		t.Helper()
		require.NoError(t, r.Seek(t.Context(), stream, 0))
		d, err = NewDecoder(func(f frame.Frame) error {
			at, _ := f.(*frame.VideoFrame).Time()
			times = append(times, at)
			return nil
		}, opts...)
		require.NoError(t, err)
		require.NoError(t, d.Add(stream))
		// Not with a real device
		hardware := d.opts.hardware
		d.opts.hardware = false
		require.NoError(t, d.open(r.input))
		defer d.close()
		d.opts.hardware = hardware
		if fails {
			s := r.input.Stream(stream)
			extra := s.CodecPar().ExtraData()
			require.NoError(t, s.CodecPar().SetExtraData(nil))
			ctx, err := d.openSoftware(s)
			require.NoError(t, s.CodecPar().SetExtraData(extra))
			require.NoError(t, err)
			ff.AVCodec_free_context(d.codecs[stream])
			d.codecs[stream], d.accel[stream] = ctx, &accel{stream: s}
		}
		count := 0
		if err := r.Decode(t.Context(), func(p *Packet) error {
			if p.StreamIndex() != stream {
				return nil
			} else if count == limit {
				return io.EOF
			}
			count++
			return d.decode(stream, p)
		}, nil); err != nil {
			return times, d, err
		}
		return times, d, d.flush()
	}

	// Fewer than the packets which are rejected before it fails, and more
	for _, limit := range []int{maxInvalidPackets / 2, maxInvalidPackets + 20} {
		want, _, err := decode(limit, false)
		require.NoError(t, err)
		require.Greater(t, len(want), limit/2)
		got, d, err := decode(limit, true, WithHardware(nil))
		require.NoError(t, err)
		assert.Equal(t, want, got)
		_, err = d.Hardware(stream)
		assert.ErrorIs(t, err, gomedia.ErrNotImplemented)

		got, _, err = decode(limit, true, WithHardware(nil), WithRequired())
		assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
		assert.True(t, errors.Is(err, ff.AVError(ff.AVERROR_INVALIDDATA)), err)
		assert.Empty(t, got)
	}
}
