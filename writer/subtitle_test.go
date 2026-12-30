package writer_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

type subtitle struct {
	at, duration time.Duration
	text         string
}

// readSubtitles returns the subtitles of a file, and passes each to fn
func readSubtitles(t *testing.T, path string, fn reader.FrameFn) []subtitle {
	t.Helper()
	r, err := reader.Open(path)
	require.NoError(t, err)
	defer r.Close()
	stream, exists := r.FirstStream(profile.Subtitle)
	require.True(t, exists)
	var result []subtitle
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		s := f.(*frame.SubtitleFrame)
		at, known := s.Time()
		assert.True(t, known)
		duration, known := s.Duration()
		assert.True(t, known)
		for _, rect := range s.Rects() {
			assert.Equal(t, ff.SUBTITLE_ASS, rect.Type())
			result = append(result, subtitle{at, duration, rect.Text()})
		}
		if fn != nil {
			f.SetStream(0)
			return fn(f)
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, decoder.Add(stream))
	require.NoError(t, r.Decode(context.Background(), nil, decoder))
	return result
}

// createSubtitles returns a writer of one stream of subtitles
func createSubtitles(t *testing.T, path, format, codec string) *writer.Writer {
	t.Helper()
	p, err := profile.NewSubtitleProfile(codec)
	require.NoError(t, err)
	w, err := writer.Create(path, profile.OutputWithName(format), writer.WithProfile(0, p))
	require.NoError(t, err)
	return w
}

func TestWriter_EncodeSubtitles(t *testing.T) {
	want := []subtitle{
		{1200 * time.Millisecond, 1500 * time.Millisecond, "0,0,Default,,0,0,0,,One\\Ntwo"},
		{4 * time.Second, time.Second, "1,0,Default,,0,0,0,,Three"},
	}
	for _, test := range []struct{ file, format, codec string }{
		{"a.srt", "srt", "srt"},
		{"a.srt", "srt", "subrip"},
		{"a.vtt", "webvtt", "webvtt"},
		{"a.ass", "ass", "ass"},
		{"a.mkv", "matroska", "ass"},
		{"b.mkv", "matroska", "srt"},
		{"a.mp4", "mp4", "mov_text"},
	} {
		t.Run(test.format+"/"+test.codec, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), test.file)
			w := createSubtitles(t, path, test.format, test.codec)

			// Plain text, whose start is after its time, and then an event
			one := ff.NewSubtitle(1_000_000)
			require.NoError(t, one.SetText("One\ntwo", 200, 1700))
			two := ff.NewSubtitle(4_000_000)
			require.NoError(t, two.SetASS("1,0,Default,,0,0,0,,Three", 0, 1000))
			for _, sub := range []*ff.AVSubtitle{one, two} {
				f := frame.NewSubtitleFrame(0, sub)
				require.NoError(t, w.Encode(f))
				require.NoError(t, f.Close())
			}
			require.NoError(t, w.Close())
			assert.Equal(t, want, readSubtitles(t, path, nil))

			// What's decoded can be encoded to another format
			srt := filepath.Join(t.TempDir(), "copy.srt")
			w = createSubtitles(t, srt, "srt", "srt")
			readSubtitles(t, path, w.Encode)
			require.NoError(t, w.Close())
			data, err := os.ReadFile(srt)
			require.NoError(t, err)
			assert.Equal(t, "1\n00:00:01,200 --> 00:00:02,700\nOne\ntwo\n\n2\n00:00:04,000 --> 00:00:05,000\nThree\n\n", string(data))
		})
	}
}

// Characters which are codes in ASS are text
func TestWriter_EncodeSubtitles_escape(t *testing.T) {
	for _, test := range []struct{ format, codec, text, want string }{
		{"srt", "srt", `{a} C:\dir`, `{a} C:\dir`},
		{"srt", "srt", `{\i1}\N`, "{\u2060\\\u2060i1}\\\u2060N"},
		{"ass", "ass", `{a} \N`, "\\{{}a} \\\u2060N"},
	} {
		path := filepath.Join(t.TempDir(), "a."+test.format)
		w := createSubtitles(t, path, test.format, test.codec)
		sub := ff.NewSubtitle(0)
		require.NoError(t, sub.SetText(test.text, 0, 1000))
		f := frame.NewSubtitleFrame(0, sub)
		require.NoError(t, w.Encode(f))
		require.NoError(t, f.Close())
		require.NoError(t, w.Close())
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Contains(t, string(data), test.want)
	}
}

// Audio has a time in the target's rate, whether or not it's converted
func TestResampler_Time(t *testing.T) {
	for _, rate := range []int{44100, 16000} {
		for _, size := range []int{0, 1024} {
			p, err := profile.NewAudioProfile("aac")
			require.NoError(t, err)
			require.NoError(t, p.Set(profile.OptionSampleRate, rate))
			require.NoError(t, p.Set(profile.OptionSampleFormat, "fltp"))
			require.NoError(t, p.Set(profile.OptionChannelLayout, "stereo"))
			resampler, err := writer.NewResampler(p.Par(), size, *p.TimeBase())
			require.NoError(t, err)

			var samples int
			check := func(f frame.Frame) error {
				audio := f.(*frame.AudioFrame)
				at, known := audio.Time()
				assert.True(t, known)
				assert.InDelta(t, float64(samples)/float64(rate), at.Seconds(), 1e-6)
				samples += audio.NumSamples()
				return nil
			}
			r, err := reader.Open("../etc/test/sample.mp3")
			require.NoError(t, err)
			stream, _ := r.FirstStream(profile.Audio)
			decoder, err := reader.NewDecoder(func(f frame.Frame) error { return resampler.Process(f, check) })
			require.NoError(t, err)
			require.NoError(t, decoder.Add(stream))
			require.NoError(t, r.Decode(context.Background(), nil, decoder))
			require.NoError(t, resampler.Process(nil, check))
			assert.Greater(t, samples, rate)
			require.NoError(t, resampler.Close())
			require.NoError(t, r.Close())
		}
	}
}
