package reader_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// Subtitles which can't be decoded are skipped, however many, and the others have their styles
func Test_Decode_subtitles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "text.mp4")
	out, err := ff.AVFormat_alloc_output(path, nil)
	require.NoError(t, err)
	stream := ff.AVFormat_new_stream(out, nil)
	stream.CodecPar().SetCodecType(ff.AVMEDIA_TYPE_SUBTITLE)
	stream.CodecPar().SetCodecID(ff.AV_CODEC_ID_MOV_TEXT)
	stream.SetTimeBase(ff.AVUtil_rational(1, 1000))
	require.NoError(t, ff.AVFormat_open_output(out, path))
	require.NoError(t, ff.AVFormat_write_header(out, nil))
	texts := append([]string{"\x00\x03one"}, slices.Repeat([]string{"\x00"}, 150)...)
	for i, data := range append(texts, "\x00\x05three", "\x00\x03end") {
		packet := ff.AVCodec_packet_alloc()
		require.NoError(t, ff.AVCodec_packet_from_data(packet, []byte(data)))
		packet.SetPts(int64(i) * 1000)
		packet.SetDts(int64(i) * 1000)
		packet.SetDuration(1000)
		ff.AVCodec_packet_rescale_ts(packet, ff.AVUtil_rational(1, 1000), stream.TimeBase())
		require.NoError(t, ff.AVFormat_interleaved_write_frame(out, packet))
		ff.AVCodec_packet_free(packet)
	}
	require.NoError(t, ff.AVFormat_write_trailer(out))
	require.NoError(t, ff.AVFormat_close_writer(out))

	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	var got []string
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		subtitle := f.(*frame.SubtitleFrame)
		assert.Contains(t, subtitle.Header(), "[V4+ Styles]")
		for _, rect := range subtitle.Rects() {
			got = append(got, rect.Text())
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, decoder.Add(0))
	require.NoError(t, r.Decode(t.Context(), nil, decoder))
	require.GreaterOrEqual(t, len(got), 2)
	assert.Contains(t, got[0], "one")
	assert.Contains(t, got[1], "three")
}

// A closed caption is shown when the last of its characters has been sent, two of which
// are with each frame
func Test_Decode_captions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "text.scc")
	const data = "Scenarist_SCC V1.0\n\n00:00:01:00\t9420 9420 94ae 94ae 9470 9470 c8e5 ecec ef80 942f 942f\n\n00:00:03:00\t942c 942c\n"
	require.NoError(t, os.WriteFile(path, []byte(data), 0o644))
	const shown, cleared = 1.3, 3.0
	for _, opts := range [][]string{nil, {"real_time=1"}} {
		r, err := reader.Open(t.Context(), path)
		require.NoError(t, err)
		defer r.Close()
		found := false
		decoder, err := reader.NewDecoder(func(f frame.Frame) error {
			subtitle := f.(*frame.SubtitleFrame)
			at, ok := subtitle.Time()
			require.True(t, ok)
			for _, rect := range subtitle.Rects() {
				if strings.Contains(rect.Text(), "Hello") {
					found = true
					assert.InDelta(t, shown, at.Seconds(), 0.04)
					if d, ok := subtitle.Duration(); opts == nil {
						assert.True(t, ok)
						assert.InDelta(t, cleared, (at + d).Seconds(), 0.04)
					}
				}
			}
			return nil
		})
		require.NoError(t, err)
		require.NoError(t, decoder.Add(0, opts...))
		require.NoError(t, r.Decode(t.Context(), nil, decoder))
		assert.True(t, found, "%v", opts)
	}
}
