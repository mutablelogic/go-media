package reader_test

import (
	"path/filepath"
	"testing"

	// Packages
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// Fonts which are attached to a Matroska file are returned with their names
func Test_Attachments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fonts.mkv")
	out, err := ff.AVFormat_alloc_output(path, nil)
	require.NoError(t, err)
	sub := ff.AVFormat_new_stream(out, nil)
	sub.CodecPar().SetCodecType(ff.AVMEDIA_TYPE_SUBTITLE)
	sub.CodecPar().SetCodecID(ff.AV_CODEC_ID_SUBRIP)
	want := []reader.Attachment{{"one.TTF", "application/octet-stream", []byte("first")}, {"two", "application/x-truetype-font", []byte("second")}, {"notes.txt", "text/plain", []byte("third")}}
	for _, a := range want {
		stream := ff.AVFormat_new_stream(out, nil)
		stream.CodecPar().SetCodecType(ff.AVMEDIA_TYPE_ATTACHMENT)
		require.NoError(t, stream.CodecPar().SetExtraData(a.Data))
		tags := ff.AVUtil_dict_alloc()
		require.NoError(t, ff.AVUtil_dict_set(tags, "filename", a.Name, 0))
		require.NoError(t, ff.AVUtil_dict_set(tags, "mimetype", a.MimeType, 0))
		stream.SetMetadata(tags)
	}
	require.NoError(t, ff.AVFormat_open_output(out, path))
	require.NoError(t, ff.AVFormat_write_header(out, nil))
	packet := ff.AVCodec_packet_alloc()
	defer ff.AVCodec_packet_free(packet)
	require.NoError(t, ff.AVCodec_packet_from_data(packet, []byte("Hello")))
	packet.SetPts(0)
	packet.SetDts(0)
	packet.SetDuration(1000)
	require.NoError(t, ff.AVFormat_interleaved_write_frame(out, packet))
	require.NoError(t, ff.AVFormat_write_trailer(out))
	require.NoError(t, ff.AVFormat_close_writer(out))

	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	got := r.Attachments()
	require.Equal(t, want, got)
	for i, font := range []bool{true, true, false} {
		assert.Equal(t, font, got[i].IsFont(), got[i].Name)
	}
}
