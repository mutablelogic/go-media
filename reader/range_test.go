package reader_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const (
	rangeRate   = 25    // Frames a second
	rangeSample = 48000 // Samples a second
)

// rangeFiles are the formats and codecs to test. libx264 makes B-frames.
var rangeFiles = []string{"mp4 mpeg4", "matroska mpeg4", "mpegts mpeg4", "mp4 libx264", "matroska libx264", "mpegts libx264"}

// rangeFile writes ten seconds of video, with a keyframe every two seconds, and of
// audio, and returns its path
func rangeFile(t *testing.T, format, codec string) string {
	t.Helper()
	video, err := profile.NewVideoProfile(codec)
	if codec != "mpeg4" && err != nil {
		t.Skip(err)
	}
	require.NoError(t, err)
	require.NoError(t, video.Set(profile.OptionKeyframeInterval, 2*rangeRate))
	audio, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "source."+format)
	w, err := writer.Create(t.Context(), path, profile.OutputWithName(format))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(video), graph.WithProfile(audio))
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size=128x96:rate=25:duration=10[out:0];sine=sample_rate=48000:duration=10[out:1]"))
	require.NoError(t, g.Run(t.Context()))
	return path
}

type picture struct {
	at  time.Duration
	sum [32]byte
}

// decoded has each picture, and each sample of audio, with the time of the first
type decoded struct {
	pictures []picture
	samples  int
	start    time.Duration
}

func decodeRange(t *testing.T, r *reader.Reader, packetfn reader.PacketFn, opts ...reader.DecodeOpt) (result decoded) {
	t.Helper()
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		switch f := f.(type) {
		case *frame.VideoFrame:
			at, _ := f.Time()
			result.pictures = append(result.pictures, picture{at, sha256.Sum256(f.Bytes(0))})
		case *frame.AudioFrame:
			at, _ := f.Time()
			if result.samples == 0 {
				result.start = at
			}
			assert.InDelta(t, float64(result.samples)/rangeSample, (at - result.start).Seconds(), 0.002)
			result.samples += f.NumSamples()
		}
		return nil
	})
	require.NoError(t, err)
	for index := range r.Streams() {
		require.NoError(t, decoder.Add(index))
	}
	require.NoError(t, r.Decode(t.Context(), packetfn, decoder, opts...))
	return result
}

// sums returns the pictures without their times
func sums(pictures []picture) (result [][32]byte) {
	for _, p := range pictures {
		result = append(result, p.sum)
	}
	return result
}

func openFile(t *testing.T, path string) *reader.Reader {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { r.Close() })
	return r
}

func Test_WithRange(t *testing.T) {
	for _, name := range rangeFiles {
		t.Run(name, func(t *testing.T) {
			format, codec, _ := strings.Cut(name, " ")
			path := rangeFile(t, format, codec)
			whole := decodeRange(t, openFile(t, path), nil)
			require.Len(t, whole.pictures, 10*rangeRate)
			r := openFile(t, path)

			// Frames are those at the time, though it isn't a keyframe's
			for _, test := range []struct{ from, to time.Duration }{
				{3 * time.Second, 5 * time.Second},
				{4 * time.Second, 4200 * time.Millisecond},
				{0, 1 * time.Second},
				{7 * time.Second, 0},
				{0, 0},
			} {
				to := test.to
				if to == 0 {
					to = 10 * time.Second
				}
				got := decodeRange(t, r, nil, reader.WithRange(test.from, test.to))
				first, last := int(test.from.Seconds()*rangeRate), int(to.Seconds()*rangeRate)
				if assert.InDelta(t, last-first, len(got.pictures), 1, "%v", test) {
					// The file starts with its audio, which may be before its video
					i := slices.Index(sums(whole.pictures), got.pictures[0].sum)
					assert.InDelta(t, first, i, 1, "%v", test)
					assert.Equal(t, sums(whole.pictures[i:i+len(got.pictures)]), sums(got.pictures), "%v", test)
					if test.from > 0 {
						assert.InDelta(t, 0, got.pictures[0].at.Seconds(), 0.041, "%v", test)
						assert.InDelta(t, 0, got.start.Seconds(), 0.002, "%v", test)
					}
				}
				if test.from > 0 && test.to > 0 {
					assert.InDelta(t, (test.to - test.from).Seconds(), float64(got.samples)/rangeSample, 0.002, "%v", test)
				}
			}
		})
	}
}

// A clip which is copied starts at zero, from a keyframe, with its streams in step
func Test_WithRange_copy(t *testing.T) {
	for _, name := range rangeFiles {
		t.Run(name, func(t *testing.T) {
			format, codec, _ := strings.Cut(name, " ")
			path := rangeFile(t, format, codec)
			whole := decodeRange(t, openFile(t, path), nil)
			for _, test := range []struct {
				from, to  time.Duration
				keyframe  int // Index of the picture it starts with
				start     time.Duration
				tolerance float64
			}{
				{5 * time.Second, 7 * time.Second, 100, 4 * time.Second, 0.1},
				{1 * time.Second, 3 * time.Second, 0, 0, 0.1},
				{9 * time.Second, 0, 200, 8 * time.Second, 0.1},
			} {
				r := openFile(t, path)
				start, err := r.KeyframeBefore(t.Context(), test.from)
				require.NoError(t, err)
				assert.InDelta(t, test.start.Seconds(), start.Seconds(), test.tolerance)

				output := profile.OutputWithName("mp4")
				var opts []writer.Opt
				for index, stream := range r.Streams() {
					opts = append(opts, writer.WithProfile(index, stream))
				}
				clip := filepath.Join(t.TempDir(), "clip.mp4")
				w, err := writer.Create(t.Context(), clip, output, opts...)
				require.NoError(t, err)
				require.NoError(t, r.Decode(t.Context(), w.WritePacket, nil, reader.WithRange(test.from, test.to)))
				require.NoError(t, w.Close())

				to := test.to
				if to == 0 {
					to = 10 * time.Second
				}
				c := openFile(t, clip)
				got := decodeRange(t, c, nil)
				length := (to - start).Seconds()
				assert.InDelta(t, length*rangeRate, len(got.pictures), 4, "%v", test)
				i := slices.Index(sums(whole.pictures), got.pictures[0].sum)
				assert.Equal(t, test.keyframe, i, "%v", test)
				assert.Equal(t, sums(whole.pictures[i:i+len(got.pictures)-3]), sums(got.pictures[:len(got.pictures)-3]), "%v", test)
				assert.InDelta(t, 0, got.pictures[0].at.Seconds(), 0.1, "%v", test)
				assert.InDelta(t, 0, got.start.Seconds(), 0.1, "%v", test)
				assert.InDelta(t, length, float64(got.samples)/rangeSample, 0.1, "%v", test)
				assert.InDelta(t, length, c.Duration().Seconds(), 0.2, "%v", test)
			}
		})
	}
}

// Packets and frames in one call are in step, from the keyframe
func Test_WithRange_both(t *testing.T) {
	r := openFile(t, rangeFile(t, "mp4", "mpeg4"))
	first := time.Duration(-1)
	got := decodeRange(t, r, func(p *reader.Packet) error {
		if at, ok := r.PacketTime(p); ok && first < 0 && p.StreamIndex() == 0 {
			first = at
		}
		return nil
	}, reader.WithRange(5*time.Second, 6*time.Second))
	assert.InDelta(t, 0, first.Seconds(), 0.001)
	assert.Len(t, got.pictures, 2*rangeRate)
	assert.InDelta(t, 0, got.pictures[0].at.Seconds(), 0.001)
	assert.InDelta(t, 2, float64(got.samples)/rangeSample, 0.03)
}

func Test_WithRange_audio(t *testing.T) {
	r := openFile(t, filepath.Join("..", "etc", "test", "jfk.wav"))
	n := 0
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		n += f.(*frame.AudioFrame).NumSamples()
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, decoder.Add(0))
	require.NoError(t, r.Decode(t.Context(), nil, decoder, reader.WithRange(1234*time.Millisecond, 5678*time.Millisecond)))
	assert.Equal(t, 4444*16, n)
}

func Test_WithRange_errors(t *testing.T) {
	path := filepath.Join("..", "etc", "test", "jfk.wav")
	r := openFile(t, path)
	none := func(*reader.Packet) error { return nil }
	for _, test := range [][2]time.Duration{{-1, 0}, {0, -1}, {2, 1}, {1, 1}} {
		assert.ErrorIs(t, r.Decode(t.Context(), none, nil, reader.WithRange(test[0], test[1])), gomedia.ErrBadParameter)
	}

	// After the end, there's nothing
	assert.Empty(t, decodeRange(t, r, nil, reader.WithRange(time.Hour, 0)).samples)

	// One which can't seek can only be read from its start
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	pipe, err := reader.NewReader(io.MultiReader(bytes.NewReader(data)))
	require.NoError(t, err)
	defer pipe.Close()
	decoder, err := reader.NewDecoder(func(frame.Frame) error { return nil })
	require.NoError(t, err)
	require.NoError(t, decoder.Add(0))
	assert.NoError(t, pipe.Decode(t.Context(), nil, decoder, reader.WithRange(0, time.Second)))
	assert.Error(t, pipe.Decode(t.Context(), nil, decoder, reader.WithRange(0, time.Second)))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = r.KeyframeBefore(ctx, time.Second)
	assert.ErrorIs(t, err, context.Canceled)
}

// A second video stream starts at its own first keyframe which is in the range
func Test_WithRange_videos(t *testing.T) {
	path := filepath.Join(t.TempDir(), "two.mkv")
	var opts []writer.Opt
	for index, video := range []struct{ width, height, interval int }{{256, 192, 50}, {128, 96, 33}} {
		p, err := profile.NewVideoProfile("mpeg4")
		require.NoError(t, err)
		require.NoError(t, p.Set(profile.OptionWidth, uint64(video.width)))
		require.NoError(t, p.Set(profile.OptionHeight, uint64(video.height)))
		require.NoError(t, p.Set(profile.OptionPixelFormat, "yuv420p"))
		require.NoError(t, p.Set(profile.OptionFrameRate, float64(rangeRate)))
		require.NoError(t, p.Set(profile.OptionKeyframeInterval, video.interval))
		opts = append(opts, writer.WithProfile(index, p))
	}
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), opts...)
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w)
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size=256x192:rate=25:duration=10[out:0];testsrc2=size=128x96:rate=25:duration=10[out:1]"))
	require.NoError(t, g.Run(t.Context()))

	// The second has keyframes at 3.96s and 5.28s, and the first at 4s
	r := openFile(t, path)
	first := make(map[int]time.Duration)
	require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
		at, ok := r.PacketTime(p)
		require.True(t, ok)
		if _, exists := first[p.StreamIndex()]; !exists {
			first[p.StreamIndex()] = at
			assert.NotZero(t, p.Flags()&ff.AV_PKT_FLAG_KEY, "stream %d", p.StreamIndex())
		}
		return nil
	}, nil, reader.WithRange(5*time.Second, 7*time.Second)))
	assert.InDelta(t, 0, first[0].Seconds(), 0.002)
	assert.InDelta(t, 1.28, first[1].Seconds(), 0.002)
}

// More channels than a frame has pointers for
func Test_WithRange_channels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "many.mka")
	p, err := profile.NewAudioProfile("wavpack")
	if err != nil {
		t.Skip(err)
	}
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(p))
	require.NoError(t, err)
	require.NoError(t, g.Parse("sine=duration=3,aformat=sample_fmts=s16p:channel_layouts=7.1.4[out:0]"))
	require.NoError(t, g.Run(t.Context()))

	n := 0
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		assert.Equal(t, 12, f.(*frame.AudioFrame).NumChannels())
		n += f.(*frame.AudioFrame).NumSamples()
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, decoder.Add(0))
	require.NoError(t, openFile(t, path).Decode(t.Context(), nil, decoder, reader.WithRange(1234*time.Millisecond, 2345*time.Millisecond)))
	assert.InDelta(t, 1.111*44100, n, 50)
}
