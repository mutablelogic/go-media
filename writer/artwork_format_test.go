package writer_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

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
// is as it was. WMA aborted, and Matroska had it as video.
func Test_Artwork_unsupported(t *testing.T) {
	artwork := writer.WithMetadata(gomedia.NewMetadata(gomedia.MetaArtwork, testJPEG(t)))
	for format, codec := range map[string]string{
		"asf": "wmav2", "asf_stream": "wmav2", "matroska": "aac", "mov": "aac", "avi": "aac", "mpegts": "aac", "aiff": "pcm_s16be", "wav": "pcm_s16le",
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
	for format, codec := range map[string]string{"mp4": "aac", "ipod": "aac", "f4v": "aac", "flac": "flac", "wtv": "mp2", "aiff": "pcm_s16be"} {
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
			if got := r.Metadata(gomedia.MetaArtwork); assert.Len(t, got, 1) {
				assert.Equal(t, artwork, got[0].Bytes())
			}
		})
	}
}
