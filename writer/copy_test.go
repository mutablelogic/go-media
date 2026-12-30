package writer_test

import (
	"crypto/sha256"
	"path/filepath"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const media = "../etc/test/"

// packets returns the hash of each packet's data, and the time of the first and
// last of each stream, by the stream's index
func packets(t *testing.T, r *reader.Reader) (map[int][][32]byte, map[int][2]float64) {
	t.Helper()
	data, at := make(map[int][][32]byte), make(map[int][2]float64)
	streams := r.Streams()
	require.NoError(t, r.Decode(t.Context(), func(p *ff.AVPacket) error {
		i := p.StreamIndex()
		if streams[i] == nil {
			return nil // Artwork
		}
		data[i] = append(data[i], sha256.Sum256(p.Bytes()))
		ts, times := float64(p.Pts())*ff.AVUtil_rational_q2d(*streams[i].TimeBase()), at[i]
		if len(data[i]) == 1 {
			times[0] = ts
		}
		times[1] = max(times[1], ts)
		at[i] = times
		return nil
	}, nil))
	return data, at
}

// open opens a file, which is closed when the test ends
func open(t *testing.T, path string) *reader.Reader {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { r.Close() })
	return r
}

// copyTo copies every stream of a file to another
func copyTo(t *testing.T, r *reader.Reader, path string, opts ...writer.Opt) error {
	t.Helper()
	output, err := profile.OutputForFile(path)
	require.NoError(t, err)
	for i, p := range r.Streams() {
		opts = append(opts, writer.WithProfile(i, p))
	}
	w, err := writer.Create(t.Context(), path, output, opts...)
	if err != nil {
		return err
	}
	if err := r.Decode(t.Context(), w.WritePacket, nil); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// The same packets are in each container, at the same times, with the streams'
// parameters
func TestWritePacket(t *testing.T) {
	for _, test := range []struct{ from, to string }{
		{"sample.mp4", "a.mp4"}, {"sample.mp4", "a.mkv"}, {"sample.mp4", "a.mov"}, {"sample_with_artwork.mp4", "a.mp4"},
		{"rotated.mp4", "a.mp4"}, {"rotated.mp4", "a.mkv"}, {"sample.mp3", "a.mp3"}, {"sample.mp3", "a.mkv"}, {"jfk.wav", "a.wav"},
	} {
		t.Run(test.from+" to "+test.to, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), test.to)
			require.NoError(t, copyTo(t, open(t, media+test.from), path))

			from, to := open(t, media+test.from), open(t, path)
			want, got := from.Streams(), to.Streams()
			require.Len(t, got, len(want))
			for i, p := range want {
				assert.Equal(t, p.Codec().Name, got[i].Codec().Name)
				assert.Equal(t, p.Par().Width(), got[i].Par().Width())
				assert.Equal(t, p.Par().SampleRate(), got[i].Par().SampleRate())
				assert.Equal(t, from.Rotation(i), to.Rotation(i))
				assert.InDelta(t, ff.AVUtil_rational_q2d(from.FrameRate(i)), ff.AVUtil_rational_q2d(to.FrameRate(i)), 0.01)
			}
			data, at := packets(t, from)
			data2, at2 := packets(t, to)
			for i := range data {
				if test.to != "a.wav" { // Whose packets are of any size
					assert.Equal(t, data[i], data2[i], "stream %d", i)
				}
				assert.InDelta(t, at[i][1]-at[i][0], at2[i][1]-at2[i][0], 0.1, "stream %d", i)
			}
		})
	}
}

// Packets are those of the streams which the writer has, and aren't changed, so
// they can also be decoded
func TestWritePacket_Some(t *testing.T) {
	r := open(t, media+"sample.mp4")
	path := filepath.Join(t.TempDir(), "a.m4a")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("ipod"), writer.WithProfile(1, r.Streams()[1]))
	require.NoError(t, err)
	frames := 0
	decoder, err := reader.NewDecoder(func(frame.Frame) error { frames++; return nil })
	require.NoError(t, err)
	require.NoError(t, decoder.Add(1))
	require.NoError(t, r.Decode(t.Context(), w.WritePacket, decoder))
	require.NoError(t, w.Close())
	assert.Equal(t, 249, frames)

	got := open(t, path)
	require.Len(t, got.Streams(), 1)
	data, _ := packets(t, got)
	assert.Len(t, data[0], 249)
}

func TestWritePacket_Errors(t *testing.T) {
	r := open(t, media+"sample.mp4")
	dir := t.TempDir()

	// A format which can't have the codec
	err := copyTo(t, r, filepath.Join(dir, "a.webm"))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	assert.ErrorContains(t, err, "h264")

	// A copied stream doesn't take frames
	w, err := writer.Create(t.Context(), filepath.Join(dir, "a.mkv"), profile.OutputWithName("matroska"), writer.WithProfile(1, r.Streams()[1]))
	require.NoError(t, err)
	f, err := frame.NewAudioFrame(1)
	require.NoError(t, err)
	defer f.Close()
	assert.ErrorIs(t, w.Encode(f), gomedia.ErrBadParameter)
	assert.ErrorIs(t, w.WritePacket(nil), gomedia.ErrBadParameter)
	require.NoError(t, w.Close())

	// Nor is one written once it's closed
	assert.ErrorIs(t, r.Decode(t.Context(), w.WritePacket, nil), gomedia.ErrBadParameter)
}

// A stream's id is what the writer is given, whatever its index in the reader is
func TestWritePacket_Renumbered(t *testing.T) {
	r := open(t, media+"sample.mp4")
	path := filepath.Join(t.TempDir(), "a.mkv")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"),
		writer.WithProfile(0, r.Streams()[1]), writer.WithProfile(5, r.Streams()[0]))
	require.NoError(t, err)
	require.NoError(t, r.Decode(t.Context(), w.WritePacket, nil))
	require.NoError(t, w.Close())

	want, _ := packets(t, open(t, media+"sample.mp4"))
	got, _ := packets(t, open(t, path))
	assert.Equal(t, want[1], got[0])
	assert.Equal(t, want[0], got[1])

	// The same stream twice
	_, err = writer.Create(t.Context(), path, profile.OutputWithName("matroska"),
		writer.WithProfile(0, r.Streams()[1]), writer.WithProfile(1, r.Streams()[1]))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
}

// The aspect ratio is kept when only the container has it, as this codec doesn't
func TestWritePacket_AspectRatio(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "from.mkv")
	p, err := profile.NewVideoProfile("ffvhuff")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionWidth, 64))
	require.NoError(t, p.Set(profile.OptionHeight, 48))
	require.NoError(t, p.Set(profile.OptionPixelFormat, "yuv420p"))
	require.NoError(t, p.Set(profile.OptionFrameRate, 25))
	require.NoError(t, p.Set(profile.OptionSampleAspectRatio, "4:3"))
	w, err := writer.Create(t.Context(), from, profile.OutputWithName("matroska"), writer.WithProfile(0, p))
	require.NoError(t, err)
	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	defer f.Close()
	f.SetPixFmt(ff.AV_PIX_FMT_YUV420P)
	f.SetWidth(64)
	f.SetHeight(48)
	require.NoError(t, f.AllocateBuffers())
	for range 5 {
		require.NoError(t, w.Encode(f))
	}
	require.NoError(t, w.Close())

	r := open(t, from)
	require.Equal(t, ff.AVUtil_rational(4, 3), r.SampleAspectRatio(0))
	require.Zero(t, r.Streams()[0].Par().SampleAspectRatio().Num())
	to := filepath.Join(dir, "to.mkv")
	require.NoError(t, copyTo(t, r, to))
	assert.Equal(t, ff.AVUtil_rational(4, 3), open(t, to).SampleAspectRatio(0))
}
