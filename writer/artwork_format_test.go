package writer_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// audioProfile returns a profile for 48 kHz stereo
func audioProfile(t *testing.T, codec, format string) *profile.AudioProfile {
	t.Helper()
	p, err := profile.NewAudioProfile(codec)
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionSampleRate, 48000))
	require.NoError(t, p.Set(profile.OptionChannelLayout, "stereo"))
	require.NoError(t, p.Set(profile.OptionSampleFormat, format))
	require.NoError(t, p.Set(profile.OptionAudioBitrate, uint64(128000)))
	return p
}

// Artwork is an error for a format which can't have it, and a file which exists
// is as it was
func Test_Artwork_unsupported(t *testing.T) {
	artwork := writer.WithMetadata(gomedia.NewMetadata(gomedia.MetaArtwork, testJPEG(t)))
	for format, codec := range map[string]string{
		"asf": "wmav2", "asf_stream": "wmav2", "mov": "aac", "avi": "aac", "mpegts": "aac", "aiff": "pcm_s16be", "wav": "pcm_s16le",
	} {
		t.Run(format, func(t *testing.T) {
			sample := "fltp"
			if codec != "wmav2" && codec != "aac" {
				sample = "s16"
			}
			p, output := audioProfile(t, codec, sample), profile.OutputWithName(format)
			path := filepath.Join(t.TempDir(), "a")
			require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
			for _, opts := range [][]writer.Opt{{artwork, writer.WithProfile(0, p)}, {artwork}} {
				_, err := writer.Create(path, output, opts...)
				assert.ErrorIs(t, err, gomedia.ErrBadParameter)
				assert.ErrorContains(t, err, "artwork")
				_, err = writer.NewWriter(new(bytes.Buffer), output, opts...)
				assert.ErrorIs(t, err, gomedia.ErrBadParameter)
			}
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, "before", string(data))

			// Its other tags aren't
			w, err := writer.Create(path, output, writer.WithProfile(0, p), writer.WithMetadata(gomedia.NewMetadata("title", "A Title")))
			require.NoError(t, err)
			require.NoError(t, w.Close())
		})
	}
}

// Artwork is read again as it was written
func Test_Artwork_supported(t *testing.T) {
	artwork := testJPEG(t)
	for format, codec := range map[string]string{"mp4": "aac", "ipod": "aac", "f4v": "aac", "matroska": "aac", "flac": "flac", "wtv": "mp2", "aiff": "pcm_s16be"} {
		t.Run(format, func(t *testing.T) {
			sample := "s16"
			if codec == "aac" {
				sample = "fltp"
			}
			output := profile.OutputWithName(format)
			if format == "aiff" {
				require.NoError(t, output.Set("write_id3v2", true))
			}
			path := filepath.Join(t.TempDir(), "a")
			w, err := writer.Create(path, output, writer.WithProfile(0, audioProfile(t, codec, sample)),
				writer.WithMetadata(gomedia.NewMetadata(gomedia.MetaArtwork, artwork)))
			require.NoError(t, err)
			f, err := frame.NewAudioFrame(0)
			require.NoError(t, err)
			defer f.Close()
			require.NoError(t, f.FromFloat32(make([]float32, 2*48000), 48000, 2))
			require.NoError(t, w.Encode(f))
			require.NoError(t, w.Close())

			r, err := reader.Open(path)
			require.NoError(t, err)
			defer r.Close()
			assert.Len(t, r.Streams(), 1)
			if got := r.Metadata(gomedia.MetaArtwork); assert.Len(t, got, 1) {
				assert.Equal(t, artwork, got[0].Bytes())
			}
		})
	}
}

// Matroska has more than one, as attached files, beside its audio and chapters
func Test_Artwork_matroska(t *testing.T) {
	jpeg, png := testJPEG(t), testPNG(t)
	output, audio := profile.OutputWithName("matroska"), writer.WithProfile(0, audioProfile(t, "aac", "fltp"))
	var data bytes.Buffer // Which can't seek
	w, err := writer.NewWriter(&data, output, audio, writer.WithMetadata(
		gomedia.NewMetadata(gomedia.MetaArtwork, png), gomedia.NewMetadata("title", "A Title"), gomedia.NewMetadata(gomedia.MetaArtwork, jpeg),
		gomedia.NewMetadata(gomedia.MetaChapter, gomedia.Chapter{End: time.Second}),
	))
	require.NoError(t, err)
	f, err := frame.NewAudioFrame(0)
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, f.FromFloat32(make([]float32, 2*48000), 48000, 2))
	require.NoError(t, w.Encode(f))
	require.NoError(t, w.Close())
	assert.Contains(t, data.String(), "cover.png")
	assert.Contains(t, data.String(), "cover-2.jpg")

	r, err := reader.NewReader(bytes.NewReader(data.Bytes()))
	require.NoError(t, err)
	defer r.Close()
	assert.Len(t, r.Streams(), 1)
	assert.Len(t, r.Metadata(gomedia.MetaChapter), 1)
	assert.Equal(t, "A Title", r.Metadata("title")[0].Value())
	if got := r.Metadata(gomedia.MetaArtwork); assert.Len(t, got, 2) {
		assert.Equal(t, png, got[0].Bytes())
		assert.Equal(t, jpeg, got[1].Bytes())
	}

	// Data which isn't an image, or is one which isn't read again as artwork
	bmp := append([]byte("BM"), make([]byte, 52)...)
	bmp[10], bmp[14], bmp[18], bmp[22], bmp[26], bmp[28] = 54, 40, 1, 1, 1, 24
	for _, data := range [][]byte{nil, []byte("not an image"), bmp} {
		_, err := writer.NewWriter(new(bytes.Buffer), output, audio, writer.WithMetadata(gomedia.NewMetadata(gomedia.MetaArtwork, data)))
		assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	}
}
