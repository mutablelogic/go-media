package writer_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color/palette"
	"image/gif"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	bmp "golang.org/x/image/bmp"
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
				_, err := writer.Create(t.Context(), path, output, opts...)
				assert.ErrorIs(t, err, gomedia.ErrBadParameter)
				assert.ErrorContains(t, err, "artwork")
				_, err = writer.NewWriter(new(bytes.Buffer), output, opts...)
				assert.ErrorIs(t, err, gomedia.ErrBadParameter)
			}
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, "before", string(data))

			// Its other tags aren't
			w, err := writer.Create(t.Context(), path, output, writer.WithProfile(0, p), writer.WithMetadata(gomedia.NewMetadata("title", "A Title")))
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
			w, err := writer.Create(t.Context(), path, output, writer.WithProfile(0, audioProfile(t, codec, sample)),
				writer.WithMetadata(gomedia.NewMetadata(gomedia.MetaArtwork, artwork)))
			require.NoError(t, err)
			f, err := frame.NewAudioFrame(0)
			require.NoError(t, err)
			defer f.Close()
			require.NoError(t, f.FromFloat32(make([]float32, 2*48000), 48000, 2))
			require.NoError(t, w.Encode(f))
			require.NoError(t, w.Close())

			r, err := reader.Open(t.Context(), path)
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
	image := append([]byte("BM"), make([]byte, 52)...)
	image[10], image[14], image[18], image[22], image[26], image[28] = 54, 40, 1, 1, 1, 24
	for _, data := range [][]byte{nil, []byte("not an image"), image} {
		_, err := writer.NewWriter(new(bytes.Buffer), output, audio, writer.WithMetadata(gomedia.NewMetadata(gomedia.MetaArtwork, data)))
		assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	}
}

// testImages returns an image of each type
func testImages(t *testing.T) map[string][]byte {
	t.Helper()
	var gifs, bmps bytes.Buffer
	require.NoError(t, gif.Encode(&gifs, image.NewPaletted(image.Rect(0, 0, 4, 4), palette.Plan9), nil))
	require.NoError(t, bmp.Encode(&bmps, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	require.NoError(t, err)
	return map[string][]byte{"jpeg": testJPEG(t), "png": testPNG(t), "gif": gifs.Bytes(), "bmp": bmps.Bytes(), "webp": webp}
}

// Each type of image is read again as it was, or is an error which leaves a file
// which exists as it was
func Test_Artwork_types(t *testing.T) {
	images := testImages(t)
	for format, test := range map[string]struct{ codec, types string }{
		"mp4":      {"aac", "jpeg png bmp"},
		"ipod":     {"aac", "jpeg png bmp"},
		"f4v":      {"aac", "jpeg png bmp"},
		"flac":     {"flac", "jpeg png bmp webp"},
		"Matroska": {"aac", "jpeg png gif"},
		"ogg":      {"flac", "jpeg png gif bmp webp"},
		"aiff":     {"pcm_s16be", "jpeg png gif bmp webp"},
		"wtv":      {"mp2", "jpeg"},
	} {
		sample := "s16"
		if test.codec == "aac" {
			sample = "fltp"
		}
		write := func(path string, artwork ...[]byte) error {
			output := profile.OutputWithName(format)
			if format == "aiff" {
				require.NoError(t, output.Set("write_id3v2", "on"))
			}
			var meta []gomedia.Metadata
			for _, data := range artwork {
				meta = append(meta, gomedia.NewMetadata(gomedia.MetaArtwork, data))
			}
			w, err := writer.Create(t.Context(), path, output, writer.WithProfile(0, audioProfile(t, test.codec, sample)), writer.WithMetadata(meta...))
			if err != nil {
				return err
			}
			f, err := frame.NewAudioFrame(0)
			require.NoError(t, err)
			defer f.Close()
			require.NoError(t, f.FromFloat32(make([]float32, 2*48000), 48000, 2))
			require.NoError(t, w.Encode(f))
			return w.Close()
		}
		check := func(name string, supported bool, artwork ...[]byte) {
			t.Run(format+"/"+name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "a")
				require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
				err := write(path, artwork...)
				if !supported {
					assert.ErrorIs(t, err, gomedia.ErrBadParameter)
					data, err := os.ReadFile(path)
					require.NoError(t, err)
					assert.Equal(t, "before", string(data))
					return
				}
				require.NoError(t, err)
				r, err := reader.Open(t.Context(), path)
				require.NoError(t, err)
				defer r.Close()
				assert.Len(t, r.Streams(), 1)
				got := r.Metadata(gomedia.MetaArtwork)
				require.Len(t, got, len(artwork))
				for i, data := range artwork {
					assert.Equal(t, data, got[i].Bytes())
				}
			})
		}
		for name, data := range images {
			check(name, slices.Contains(strings.Fields(test.types), name), data)
		}
		check("two", format != "wtv", images["jpeg"], images["png"])
		check("other", false, []byte("not an image"))
	}
}
