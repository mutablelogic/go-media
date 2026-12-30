package writer_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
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
	r, err := reader.Open(t.Context(), path)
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
	w, err := writer.Create(t.Context(), path, profile.OutputWithName(format), writer.WithProfile(0, p))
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

// encodeText writes subtitles of plain text, each with a start and end in milliseconds
func encodeText(t *testing.T, w *writer.Writer, at int64, text string, end uint32) {
	t.Helper()
	sub := ff.NewSubtitle(at * 1000)
	require.NoError(t, sub.SetText(text, 0, end))
	f := frame.NewSubtitleFrame(0, sub)
	defer f.Close()
	require.NoError(t, w.Encode(f))
}

// text returns the text of an ASS event
func text(event string) string {
	return strings.SplitN(event, ",", 9)[8]
}

// Plain text is read back as it was, with a space on an empty line
func TestWriter_EncodeSubtitles_markup(t *testing.T) {
	for _, format := range []string{"srt", "webvtt"} {
		for _, test := range []struct{ text, want string }{
			{"if a < b & c > d", "if a < b & c > d"},
			{"one\n\ntwo\n\n", "one\\N\u00a0\\Ntwo"},
			{"\n\none", "\u00a0\\N\u00a0\\None"},
			{"a <i>b</i> <<c>> &lt;", "a <i>b</i> <<c>> &lt;"},
		} {
			path := filepath.Join(t.TempDir(), "a."+format)
			w := createSubtitles(t, path, format, format)
			encodeText(t, w, 0, test.text, 1000)
			encodeText(t, w, 2000, "next", 1000)
			require.NoError(t, w.Close())
			got := readSubtitles(t, path, nil)
			require.Len(t, got, 2, "%s: %q", format, test.text)
			assert.Equal(t, test.want, strings.ReplaceAll(text(got[0].text), "\u2060", ""), format)
			assert.Equal(t, "next", text(got[1].text))
		}
	}

	// An event's codes aren't text
	path := filepath.Join(t.TempDir(), "a.vtt")
	w := createSubtitles(t, path, "webvtt", "webvtt")
	sub := ff.NewSubtitle(0)
	require.NoError(t, sub.SetASS(`0,0,Default,,0,0,0,,{\c&HFFFFFF&}a {\i1}<b>{\i0}\N{\pos(1,2)}\N&`, 0, 1000))
	f := frame.NewSubtitleFrame(0, sub)
	require.NoError(t, w.Encode(f))
	require.NoError(t, f.Close())
	require.NoError(t, w.Close())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "a <i>&lt;b&gt;</i>\n\u00a0\n&amp;\n")
}

// A subtitle without an end is shown until the next one, and the last for five seconds
func TestWriter_EncodeSubtitles_end(t *testing.T) {
	for _, unknown := range []uint32{0, math.MaxUint32} {
		for _, format := range []string{"srt", "webvtt", "ass", "matroska"} {
			path := filepath.Join(t.TempDir(), "a."+format)
			codec := format
			if format == "matroska" {
				codec = "ass"
			}
			w := createSubtitles(t, path, format, codec)
			encodeText(t, w, 1000, "a", unknown)
			encodeText(t, w, 1000, "b", unknown)
			encodeText(t, w, 1000, "c", 500)
			encodeText(t, w, 3000, "d", 1000)
			encodeText(t, w, 5000, "e", unknown)

			// Nothing is shown from here
			f := frame.NewSubtitleFrame(0, ff.NewSubtitle(6_000_000))
			require.NoError(t, w.Encode(f))
			encodeText(t, w, 8000, "f", unknown)
			require.NoError(t, w.Close())

			var got []subtitle
			for _, s := range readSubtitles(t, path, nil) {
				got = append(got, subtitle{s.at / time.Millisecond, s.duration / time.Millisecond, text(s.text)})
			}
			assert.Equal(t, []subtitle{{1000, 2000, "a"}, {1000, 2000, "b"}, {1000, 500, "c"}, {3000, 1000, "d"}, {5000, 1000, "e"}, {8000, 5000, "f"}}, got, format)
		}
	}
}

// Events have their own numbers in the stream, whatever those they had
func TestWriter_EncodeSubtitles_number(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.mkv")
	w := createSubtitles(t, path, "matroska", "ass")
	for i := range 3 {
		sub := ff.NewSubtitle(int64(i) * 1_000_000)
		require.NoError(t, sub.SetASS("0,2,Default,,0,0,0,,a, b", 0, 1000))
		f := frame.NewSubtitleFrame(0, sub)
		require.NoError(t, w.Encode(f))
		require.NoError(t, f.Close())
	}
	require.NoError(t, w.Close())
	for i, s := range readSubtitles(t, path, nil) {
		assert.Equal(t, fmt.Sprintf("%d,2,Default,,0,0,0,,a, b", i), s.text)
	}
}

// pgs returns a Blu-ray subtitle file with a picture at one second, and nothing at three
func pgs() []byte {
	var file bytes.Buffer
	segment := func(at uint32, kind byte, data ...byte) {
		file.WriteString("PG")
		binary.Write(&file, binary.BigEndian, []uint32{at * 90000, 0})
		file.WriteByte(kind)
		binary.Write(&file, binary.BigEndian, uint16(len(data)))
		file.Write(data)
	}
	line := []byte{1, 1, 1, 1, 1, 1, 1, 1, 0, 0}
	object := bytes.Repeat(line, 8)
	const width, height = 720 >> 8, 576 >> 8
	const w, h = 720 & 0xff, 576 & 0xff
	segment(1, 0x16, width, w, height, h, 0x10, 0, 1, 0x80, 0, 0, 1, 0, 0, 0, 0, 0, 16, 0, 16)
	segment(1, 0x17, 1, 0, 0, 16, 0, 16, 0, 8, 0, 8)
	segment(1, 0x14, 0, 0, 1, 235, 128, 128, 255)
	segment(1, 0x15, append([]byte{0, 0, 0, 0xc0, 0, 0, byte(len(object) + 4), 0, 8, 0, 8}, object...)...)
	segment(1, 0x80)
	segment(3, 0x16, width, w, height, h, 0x10, 0, 2, 0, 0, 0, 0)
	segment(3, 0x17, 1, 0, 0, 16, 0, 16, 0, 8, 0, 8)
	segment(3, 0x80)
	return file.Bytes()
}

// A picture's end isn't known until it's cleared
func TestEncoder_Subtitles_pictures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.sup")
	require.NoError(t, os.WriteFile(path, pgs(), 0o644))
	for codec, want := range map[string][][2]int64{
		"dvdsub": {{1000, 2000}},
		"dvbsub": {{1000, 0}, {3000, 0}},
	} {
		var got [][2]int64
		encoder, err := writer.NewEncoder(func(p *ff.AVPacket) error {
			if p != nil {
				got = append(got, [2]int64{p.Pts(), p.Duration()})
			}
			return nil
		})
		require.NoError(t, err)
		p, err := profile.NewSubtitleProfile(codec)
		require.NoError(t, err)
		require.NoError(t, encoder.Add(0, p))
		r, err := reader.Open(t.Context(), path)
		require.NoError(t, err)
		decoder, err := reader.NewDecoder(encoder.Encode)
		require.NoError(t, err)
		require.NoError(t, decoder.Add(0))
		require.NoError(t, r.Decode(context.Background(), nil, decoder))
		require.NoError(t, encoder.Flush(0))
		require.NoError(t, encoder.Close())
		require.NoError(t, r.Close())
		assert.Equal(t, want, got, codec)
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
			r, err := reader.Open(t.Context(), "../etc/test/sample.mp3")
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
