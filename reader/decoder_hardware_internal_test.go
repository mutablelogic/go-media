package reader

import (
	"context"
	"encoding/binary"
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
// first packet. In place of the device's decoder there's one without the codec's headers,
// which rejects every packet, or one which skips every frame, without an error.
func Test_DecoderHardware_Fallback(t *testing.T) {
	r, err := Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	defer r.Close()
	stream, exists := r.BestStream(profile.Video)
	require.True(t, exists)

	var options []string
	var onFrame func(*Decoder)
	ctx := t.Context()
	decode := func(limit int, fails string, opts ...DecoderOpt) (times []time.Duration, d *Decoder, err error) {
		t.Helper()
		require.NoError(t, r.Seek(t.Context(), stream, 0))
		d, err = NewDecoder(func(f frame.Frame) error {
			at, _ := f.(*frame.VideoFrame).Time()
			times = append(times, at)
			if onFrame != nil {
				onFrame(d)
			}
			return nil
		}, opts...)
		require.NoError(t, err)
		require.NoError(t, d.Add(stream, options...))
		// Not with a real device
		hardware := d.opts.hardware
		d.opts.hardware = false
		require.NoError(t, d.open(r.input))
		defer d.close()
		d.opts.hardware = hardware
		if fails != "" {
			s := r.input.Stream(stream)
			extra := s.CodecPar().ExtraData()
			if fails == "rejects" {
				require.NoError(t, s.CodecPar().SetExtraData(nil))
			} else {
				d.options[stream] = []string{"skip_frame=all"}
			}
			ctx, err := d.openSoftware(s)
			require.NoError(t, s.CodecPar().SetExtraData(extra))
			d.options[stream] = options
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
			return d.decode(ctx, stream, p)
		}, nil); err != nil {
			return times, d, err
		}
		return times, d, d.flush(ctx)
	}

	// Fewer than the packets which are held, and more
	for _, limit := range []int{maxHeldPackets / 2, maxHeldPackets + 60} {
		want, _, err := decode(limit, "")
		require.NoError(t, err)
		require.Greater(t, len(want), limit/2)
		for _, fails := range []string{"rejects", "skips"} {
			got, d, err := decode(limit, fails, WithHardware(nil))
			require.NoError(t, err)
			assert.Equal(t, want, got)
			_, reason := d.Hardware(stream)
			assert.ErrorIs(t, reason, gomedia.ErrNotImplemented)
			assert.Equal(t, fails == "rejects", errors.Is(reason, ff.AVError(ff.AVERROR_INVALIDDATA)), reason)

			got, _, err = decode(limit, fails, WithHardware(nil), WithRequired())
			assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
			assert.Empty(t, got)
		}

		// A stream is removed while the packets which were held are decoded
		onFrame = func(d *Decoder) { d.Remove(stream) }
		got, _, err := decode(limit, "rejects", WithHardware(nil))
		onFrame = nil
		require.NoError(t, err)
		assert.Less(t, len(got), 3)

		// So is cancelling, by the context
		cancelled, cancel := context.WithCancel(t.Context())
		onFrame, ctx = func(*Decoder) { cancel() }, cancelled
		got, _, err = decode(limit, "rejects", WithHardware(nil))
		onFrame, ctx = nil, t.Context()
		cancel()
		assert.ErrorIs(t, err, context.Canceled)
		assert.Less(t, len(got), 3)

		// There are no frames when the options skip them, which isn't the device failing
		options = []string{"skip_frame=all"}
		got, d, err := decode(limit, "skips", WithHardware(nil), WithRequired())
		options = nil
		require.NoError(t, err)
		assert.Empty(t, got)
		_, reason := d.Hardware(stream)
		assert.ErrorIs(t, reason, gomedia.ErrNotFound)
	}
}

// An option is one of a codec's when any of its decoders has it
func Test_DecoderHardware_Option(t *testing.T) {
	native := ff.AVCodec_find_decoder_by_name("av1")
	require.NotNil(t, native)
	av1 := native.ID()
	assert.True(t, isDecoderOption(av1, "operating_point"))
	assert.Equal(t, ff.AVCodec_find_decoder_by_name("libdav1d") != nil, isDecoderOption(av1, "max_frame_delay"))
	assert.False(t, isDecoderOption(av1, "skip_framed"))
	assert.False(t, isDecoderOption(ff.AVCodec_find_decoder_by_name("mpeg4").ID(), "operating_point"))
}

// Sound and subtitles aren't decoded on a device, and the decoder says so
func Test_DecoderHardware_Audio(t *testing.T) {
	r, err := Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	defer r.Close()
	stream, exists := r.BestStream(profile.Audio)
	require.True(t, exists)
	d, err := NewDecoder(func(frame.Frame) error { return io.EOF }, WithHardware(nil), WithRequired())
	require.NoError(t, err)
	require.NoError(t, d.Add(stream))
	require.NoError(t, r.Decode(t.Context(), nil, d))
	_, err = d.Hardware(stream)
	assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
}

// Packets are held up to a size, as well as a number
func Test_DecoderHardware_Held(t *testing.T) {
	packet := ff.AVCodec_packet_alloc()
	defer ff.AVCodec_packet_free(packet)
	require.NoError(t, ff.AVCodec_packet_from_data(packet, make([]byte, 1000)))
	var a accel
	for range 3 {
		require.NoError(t, a.hold(packet))
	}
	assert.Equal(t, 3000, a.size)
	a.release()
	assert.Zero(t, a.size)
	assert.Empty(t, a.held)
}

// A device which gives no frames, without an error, and software which has to wait for
// them: it keeps what it has of the packets before, however many there are
func Test_DecoderHardware_Beside(t *testing.T) {
	r, err := Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	defer r.Close()
	stream, exists := r.BestStream(profile.Video)
	require.True(t, exists)
	s := r.input.Stream(stream)

	// The packets, with start codes in place of lengths, and the codec's headers, which
	// have lengths of two bytes and counts before them
	start := []byte{0, 0, 0, 1}
	var packets [][]byte
	var other []byte // One which isn't a keyframe
	require.NoError(t, r.Decode(t.Context(), func(p *Packet) error {
		if p.StreamIndex() != stream {
			return nil
		}
		var data []byte
		for in := p.Bytes(); len(in) > 4; {
			n := int(binary.BigEndian.Uint32(in))
			data = append(append(data, start...), in[4:4+n]...)
			in = in[4+n:]
		}
		if packets = append(packets, data); other == nil && p.Flags()&int(ff.AV_PKT_FLAG_KEY) == 0 {
			other = data
		}
		return nil
	}, nil))
	require.NotNil(t, other)
	extra := s.CodecPar().ExtraData()
	require.EqualValues(t, 1, extra[0])
	var headers []byte
	in := extra[5:]
	for range 2 {
		count := int(in[0] & 0x1F)
		in = in[1:]
		for range count {
			n := int(binary.BigEndian.Uint16(in))
			headers = append(append(headers, start...), in[2:2+n]...)
			in = in[2+n:]
		}
	}

	// The device rejects what software does, or takes anything
	device, rejects, takes := "", "rejects", "takes"
	var onPacket func(*Decoder, int)
	decode := func(packets [][]byte, opts ...DecoderOpt) (frames, sent int, err error) {
		t.Helper()
		d, err := NewDecoder(func(frame.Frame) error { frames++; return nil }, opts...)
		require.NoError(t, err)
		require.NoError(t, d.Add(stream))
		d.opts.hardware = false
		require.NoError(t, s.CodecPar().SetExtraData(nil))
		defer func() { require.NoError(t, s.CodecPar().SetExtraData(extra)) }()
		require.NoError(t, d.open(r.input))
		defer d.close()
		if device != "" {
			var ctx *ff.AVCodecContext
			if device == rejects {
				d.options[stream] = []string{"skip_frame=all"}
				ctx, err = d.openSoftware(s)
				require.NoError(t, err)
				d.options[stream] = nil
			} else {
				// It takes whatever has no start codes, and has no frames
				codec := ff.AVCodec_find_decoder_by_name("mpeg2video")
				ctx = ff.AVCodec_alloc_context(codec)
				require.NoError(t, ff.AVCodec_open(ctx, codec, nil))
			}
			ff.AVCodec_free_context(d.codecs[stream])
			d.codecs[stream], d.accel[stream] = ctx, &accel{stream: s}
		}
		packet := ff.AVCodec_packet_alloc()
		defer ff.AVCodec_packet_free(packet)
		for i, data := range packets {
			ff.AVCodec_packet_unref(packet)
			require.NoError(t, ff.AVCodec_packet_from_data(packet, data))
			packet.SetPts(int64(i))
			packet.SetDts(int64(i))
			if onPacket != nil {
				onPacket(d, i)
			}
			if err := d.decode(t.Context(), stream, packet); err != nil {
				return frames, i + 1, err
			}
		}
		return frames, len(packets), d.flush(t.Context())
	}

	// The headers are only before the first keyframe, many packets earlier
	for _, before := range []int{1, maxHeldPackets, 2*maxHeldPackets + 10} {
		all := [][]byte{headers}
		for range before {
			all = append(all, other)
		}
		all = append(all, packets...)
		device = ""
		want, _, err := decode(all)
		require.NoError(t, err)
		require.Greater(t, want, len(packets)/2)
		device = rejects
		got, _, err := decode(all)
		require.NoError(t, err)
		assert.Equal(t, want, got, before)

		_, _, err = decode(all, WithHardware(nil), WithRequired())
		assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
	}

	// Neither can decode any, which is the same error at the same packet as software alone
	invalid := make([][]byte, 2*maxInvalidPackets)
	for i := range invalid {
		invalid[i] = []byte{1, 2, 3, 4, 5, 6, 7, 8}
	}
	device = ""
	_, want, err := decode(invalid)
	require.ErrorIs(t, err, ff.AVError(ff.AVERROR_INVALIDDATA))
	device = rejects
	_, got, err := decode(invalid)
	assert.ErrorIs(t, err, ff.AVError(ff.AVERROR_INVALIDDATA))
	assert.Equal(t, want, got)

	// The device doesn't say so, and might have a frame later, so it's an error at the end
	device = takes
	_, got, err = decode(invalid)
	assert.ErrorIs(t, err, ff.AVError(ff.AVERROR_INVALIDDATA))
	assert.Equal(t, len(invalid), got)
	_, _, err = decode(invalid[:maxInvalidPackets-1])
	assert.NoError(t, err)

	// A stream which is removed has no frames, though software has its headers
	device = rejects
	onPacket = func(d *Decoder, i int) {
		if i == maxHeldPackets+5 {
			d.Remove(stream)
		}
	}
	all := [][]byte{headers}
	for range maxHeldPackets + 10 {
		all = append(all, other)
	}
	frames, _, err := decode(append(all, packets...))
	assert.NoError(t, err)
	assert.Zero(t, frames)
}
