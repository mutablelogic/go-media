package reader_test

import (
	"path/filepath"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A subtitle which can't be decoded is skipped, and the others have their styles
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
	for i, data := range []string{"\x00\x03one", "\x00", "\x00\x05three"} {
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
	require.Len(t, got, 2)
	assert.Contains(t, got[0], "one")
	assert.Contains(t, got[1], "three")
}
