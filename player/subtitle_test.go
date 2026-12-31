package player_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"math"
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
	player "github.com/mutablelogic/go-media/player"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const second = time.Second

// write writes a file, and opens it
func write(t *testing.T, name, data string) *reader.Reader {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(data), 0o644))
	return open(t, path)
}

// load loads subtitles, which don't need the main thread
func load(t *testing.T, p *player.Player, r *reader.Reader) int {
	t.Helper()
	id, err := p.LoadSubtitles(t.Context(), r)
	require.NoError(t, err)
	require.Equal(t, id, p.Subtitles())
	return id
}

// box returns the part of a window which isn't black, or whose pixels are a color
func box(data []byte, w int, color ...byte) (b image.Rectangle) {
	for i := 0; i < len(data); i += 4 {
		if v := data[i : i+3]; (len(color) == 0 && max(v[0], v[1], v[2]) > 40) || (len(color) > 0 && near(v, color)) {
			b = b.Union(image.Rect(i/4%w, i/4/w, i/4%w+1, i/4/w+1))
		}
	}
	return b
}

func near(a, b []byte) bool {
	for i := range a {
		if max(a[i], b[i])-min(a[i], b[i]) > 6 {
			return false
		}
	}
	return true
}

func drawn(t *testing.T, p *player.Player, pos time.Duration, w, h int) (data []byte, changed bool) {
	t.Helper()
	require.NoError(t, onMain(func() (err error) { data, changed, err = p.DrawSubtitles(pos, w, h); return err }))
	require.Len(t, data, w*h*4)
	return data, changed
}

// black shows a picture without any light in it
func black(t *testing.T, p *player.Player, w, h int) {
	t.Helper()
	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	defer f.Close()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	require.NoError(t, f.FromImage(img))
	require.NoError(t, onMain(func() error { _, _, err := p.Draw(f, false, 0, w, h); return err }))
}

// sup returns a Blu-ray disc's subtitles, for video of a size: a white rectangle from one
// second to two
func sup(width, height int, rect image.Rectangle) string {
	be := binary.BigEndian
	u16 := func(v ...int) (b []byte) {
		for _, v := range v {
			b = be.AppendUint16(b, uint16(v))
		}
		return b
	}
	var out []byte
	segment := func(at time.Duration, kind byte, data ...[]byte) {
		body := bytes.Join(data, nil)
		out = append(out, "PG"...)
		out = be.AppendUint32(out, uint32(at*90000/time.Second))
		out = append(out, 0, 0, 0, 0, kind)
		out = append(append(out, u16(len(body))...), body...)
	}
	w, h := rect.Dx(), rect.Dy()
	var rle []byte
	for range h {
		rle = append(rle, 0, 0xC0|byte(w>>8), byte(w), 1, 0, 0)
	}
	window := append([]byte{1, 0}, u16(rect.Min.X, rect.Min.Y, w, h)...)
	segment(second, 0x16, u16(width, height), []byte{0x10, 0, 1, 0x80, 0, 0, 1, 0, 0, 0, 0}, u16(rect.Min.X, rect.Min.Y))
	segment(second, 0x17, window)
	segment(second, 0x14, []byte{0, 0, 1, 235, 128, 128, 255})
	segment(second, 0x15, []byte{0, 0, 0, 0xC0, 0}, u16(len(rle)+4, w, h), rle)
	segment(second, 0x80)
	segment(2*second, 0x16, u16(width, height), []byte{0x10, 0, 2, 0, 0, 0, 0})
	segment(2*second, 0x17, window)
	segment(2*second, 0x80)
	return string(out)
}

const srt = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"

const styled = `[Script Info]
ScriptType: v4.00+
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Top,Arial,40,&H000000FF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,0,0,8,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:01.00,0:00:02.00,Top,,0,0,0,,Hello
`

////////////////////////////////////////////////////////////////////////////////
// TESTS

// Text is drawn at the bottom of the video while it's shown, as sharp as the window
func Test_Subtitles_text(t *testing.T) {
	p := newPlayer(t)
	black(t, p, 160, 90)
	id := load(t, p, write(t, "text.srt", srt))
	for pos, shown := range map[time.Duration]bool{0: false, 999 * time.Millisecond: false, second: true, 1999 * time.Millisecond: true, 2 * second: false} {
		data, _ := drawn(t, p, pos, 640, 360)
		assert.Equal(t, shown, !box(data, 640).Empty(), pos)
	}

	// It's only drawn again when something changes
	drawn(t, p, 0, 640, 360)
	data, changed := drawn(t, p, second, 640, 360)
	assert.True(t, changed)
	small := box(data, 640)
	assert.Greater(t, small.Min.Y, 270)
	assert.InDelta(t, 320, (small.Min.X+small.Max.X)/2, 4)
	_, changed = drawn(t, p, second+500*time.Millisecond, 640, 360)
	assert.False(t, changed)
	data, changed = drawn(t, p, second, 1280, 720)
	assert.True(t, changed)
	assert.InDelta(t, 2, float64(box(data, 1280).Dx())/float64(small.Dx()), 0.1)

	// In a window which is taller, it's still over the video
	data, _ = drawn(t, p, second, 640, 720)
	assert.Less(t, box(data, 640).Max.Y, 541)

	require.NoError(t, p.SetSubtitles(player.NoSubtitles))
	data, changed = drawn(t, p, second, 640, 720)
	assert.True(t, changed)
	assert.True(t, box(data, 640).Empty())
	require.NoError(t, p.SetSubtitles(id))
	data, _ = drawn(t, p, second, 640, 720)
	assert.False(t, box(data, 640).Empty())
	assert.ErrorIs(t, p.SetSubtitles(5), gomedia.ErrNotFound)
}

// ASS has its own styles
func Test_Subtitles_styled(t *testing.T) {
	p := newPlayer(t)
	black(t, p, 640, 360)
	load(t, p, write(t, "text.ass", styled))
	data, _ := drawn(t, p, second, 640, 360)
	b := box(data, 640, 255, 0, 0)
	require.False(t, b.Empty(), "it's red")
	assert.Less(t, b.Max.Y, 80)
}

// Pictures are where they say, in proportion, and in the window when the film's black bars
// have been cut off
func Test_Subtitles_pictures(t *testing.T) {
	rect := image.Rect(600, 900, 1320, 1000)
	for _, test := range []struct {
		name          string
		width, height int // of the video
		w, h          int // of the window
		want          image.Rectangle
	}{
		{"same", 192, 108, 960, 540, image.Rect(300, 450, 660, 500)},
		{"cut", 192, 80, 960, 400, image.Rect(300, 350, 660, 400)},
		{"sides cut", 144, 108, 720, 540, image.Rect(180, 450, 540, 500)},
		{"cut, with bars", 192, 80, 960, 540, image.Rect(300, 450, 660, 500)},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newPlayer(t)
			black(t, p, test.width, test.height)
			load(t, p, write(t, "disc.sup", sup(1920, 1080, rect)))
			for _, pos := range []time.Duration{0, 2 * second, 3 * second} {
				data, _ := drawn(t, p, pos, test.w, test.h)
				assert.True(t, box(data, test.w).Empty(), pos)
			}
			data, _ := drawn(t, p, second, test.w, test.h)
			got := box(data, test.w, 255, 255, 255)
			for i, want := range []int{test.want.Min.X, test.want.Min.Y, test.want.Max.X, test.want.Max.Y} {
				assert.InDelta(t, want, []int{got.Min.X, got.Min.Y, got.Max.X, got.Max.Y}[i], 2, got)
			}
		})
	}

	// A DVD's pixels aren't square
	p := newPlayer(t)
	black(t, p, 160, 90)
	load(t, p, write(t, "dvd.sup", sup(720, 576, image.Rect(180, 288, 540, 432))))
	data, _ := drawn(t, p, second, 640, 360)
	got := box(data, 640, 255, 255, 255)
	assert.InDelta(t, 160, got.Min.X, 2)
	assert.InDelta(t, 480, got.Max.X, 2)
	assert.InDelta(t, 270, got.Max.Y, 2)
}

// A subtitle without an end is shown until the next, and one which is read again after a
// seek isn't drawn twice
func Test_Subtitles_again(t *testing.T) {
	p := newPlayer(t)
	black(t, p, 640, 360)
	add := func(at time.Duration, line string, end uint32) {
		sub := ff.NewSubtitle(at.Microseconds())
		if line != "" {
			require.NoError(t, sub.SetASS("0,0,Default,,0,0,0,,"+line, 0, end))
		}
		f := frame.NewSubtitleFrame(3, sub)
		defer f.Close()
		require.NoError(t, p.AddSubtitles(f, 10*second))
	}
	add(11*second, "one", math.MaxUint32)
	require.NoError(t, p.SetSubtitles(3))
	data, _ := drawn(t, p, 60*second, 640, 360)
	one := box(data, 640)
	require.False(t, one.Empty())
	add(11*second, "one", math.MaxUint32)
	data, _ = drawn(t, p, 60*second, 640, 360)
	assert.Equal(t, one, box(data, 640))
	add(13*second, "", 0)
	for pos, shown := range map[time.Duration]bool{second: true, 2 * second: true, 3 * second: false} {
		data, _ := drawn(t, p, pos, 640, 360)
		assert.Equal(t, shown, !box(data, 640).Empty(), pos)
	}
	add(11*second, "one", math.MaxUint32)
	data, _ = drawn(t, p, 3*second, 640, 360)
	assert.True(t, box(data, 640).Empty())
}

// text adds an event to a stream
func text(t *testing.T, p *player.Player, header, event string, start, end time.Duration) {
	t.Helper()
	sub := ff.NewSubtitle(start.Microseconds())
	ms := uint32(math.MaxUint32)
	if end != 0 {
		ms = uint32((end - start).Milliseconds())
	}
	require.NoError(t, sub.SetASS(event, 0, ms))
	f := frame.NewSubtitleFrame(3, sub)
	defer f.Close()
	f.SetHeader(header)
	require.NoError(t, p.AddSubtitles(f, 0))
}

// Those which have no end are until the next, even when that's read later, and aren't shown
// past what's been read
func Test_Subtitles_order(t *testing.T) {
	p := newPlayer(t)
	black(t, p, 640, 360)
	const event = "0,0,Default,,0,0,0,,"
	shown := func(pos time.Duration) image.Rectangle {
		data, _ := drawn(t, p, pos, 640, 360)
		return box(data, 640)
	}
	text(t, p, "", event+"a", 10*second, 0)
	require.NoError(t, p.SetSubtitles(3))
	short := shown(10 * second)
	require.False(t, short.Empty())
	p.Sought(11 * second)
	assert.True(t, shown(60*second).Empty(), "what's between hasn't been read")
	assert.False(t, shown(10*second).Empty())
	text(t, p, "", event+"long line", 65*second, 0)
	p.Sought(66 * second)
	text(t, p, "", event+"a", 10*second, 0)
	text(t, p, "", event+"another line", 12*second, 0)
	assert.Equal(t, short, shown(11*second))
	assert.Greater(t, shown(13*second).Dx(), 2*short.Dx())

	// One which ends as it starts isn't shown, and one from before the start is
	p.Forget()
	text(t, p, "", event+"never", second, second)
	assert.Error(t, p.SetSubtitles(3))
	text(t, p, "", event+"early", -second, 0)
	require.NoError(t, p.SetSubtitles(3))
	assert.False(t, shown(second).Empty())
}

// ASS which overlaps is drawn in the order of the script, not the one it's read in
func Test_Subtitles_layers(t *testing.T) {
	p := newPlayer(t)
	black(t, p, 640, 360)
	const square = `Top,,0,0,0,,{\an7\pos(0,0)\p1\c&H%s&}m 0 0 l 100 0 100 100 0 100`
	header := styled[:strings.Index(styled, "Dialogue:")]
	text(t, p, header, "7,0,"+fmt.Sprintf(square, "0000FF"), 9*second, 20*second)
	text(t, p, header, "3,0,"+fmt.Sprintf(square, "00FF00"), 10*second, 20*second)
	require.NoError(t, p.SetSubtitles(3))
	data, _ := drawn(t, p, 11*second, 640, 360)
	assert.Equal(t, []byte{255, 0, 0}, data[(50*640+50)*4:][:3])
}

// Text which isn't ASS is drawn as it is
func Test_Subtitles_plain(t *testing.T) {
	p := newPlayer(t)
	black(t, p, 640, 360)
	sub := ff.NewSubtitle(0)
	require.NoError(t, sub.SetText("{one}\ntwo", 0, 1000))
	f := frame.NewSubtitleFrame(3, sub)
	defer f.Close()
	require.NoError(t, p.AddSubtitles(f, 0))
	require.NoError(t, p.SetSubtitles(3))
	data, _ := drawn(t, p, 0, 640, 360)
	b := box(data, 640)
	assert.Greater(t, b.Dy(), 28, "two lines")
	assert.Greater(t, b.Dx(), 40, "the braces aren't a style")
}

// The key shows the last which were shown, and with shift, each in turn
func Test_Subtitles_key(t *testing.T) {
	var told []int
	p := newPlayer(t, player.WithSubtitlesFunc(func(stream int) { told = append(told, stream) }))
	p.Toggle()
	assert.Equal(t, player.NoSubtitles, p.Subtitles(), "there are none")
	first, second := load(t, p, write(t, "1.srt", srt)), load(t, p, write(t, "2.srt", srt))
	require.NotEqual(t, first, second)
	p.Toggle()
	assert.Equal(t, player.NoSubtitles, p.Subtitles())
	p.Toggle()
	assert.Equal(t, second, p.Subtitles())
	p.Cycle()
	assert.Equal(t, first, p.Subtitles())
	p.Cycle()
	assert.Equal(t, second, p.Subtitles())
	assert.Equal(t, []int{player.NoSubtitles, player.NoSubtitles, second, first, second}, told)

	// Those of a video are from when that starts
	black(t, p, 320, 180)
	load(t, p, movie(t, 10*time.Second))
	data, _ := drawn(t, p, time.Second, 320, 180)
	assert.False(t, box(data, 320).Empty())

	_, err := p.LoadSubtitles(t.Context(), open(t, media+"sample.mp3"))
	assert.ErrorIs(t, err, gomedia.ErrNotFound)
	_, err = p.LoadSubtitles(t.Context(), nil)
	assert.Error(t, err)
}

// forced copies a file, with a stream which is only for what's said in another language, and
// the default
func forced(t *testing.T, r *reader.Reader, path string, stream int) *reader.Reader {
	t.Helper()
	out, err := ff.AVFormat_create_file(path, nil)
	require.NoError(t, err)
	streams := r.Streams()
	for i := range len(streams) {
		s := ff.AVFormat_new_stream(out, nil)
		require.NoError(t, ff.AVCodec_parameters_copy(s.CodecPar(), streams[i].Par()))
		s.SetTimeBase(*streams[i].TimeBase())
		if i == stream {
			s.SetDisposition(ff.AV_DISPOSITION_DEFAULT | ff.AV_DISPOSITION_FORCED)
		}
	}
	require.NoError(t, ff.AVFormat_write_header(out, nil))
	require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error { return ff.AVFormat_interleaved_write_frame(out, p) }, nil))
	require.NoError(t, ff.AVFormat_write_trailer(out))
	require.NoError(t, ff.AVFormat_close_writer(out))
	return open(t, path)
}

// movie returns a file whose video starts at a time, with two streams of subtitles, each
// shown for a second from half a second after that
func movie(t *testing.T, start time.Duration) *reader.Reader {
	t.Helper()
	dir := t.TempDir()
	video, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	text, err := profile.NewSubtitleProfile("srt")
	require.NoError(t, err)
	w, err := writer.Create(t.Context(), filepath.Join(dir, "video.mkv"), profile.OutputWithName("matroska"))
	require.NoError(t, err)
	g := graph.New()
	_, err = g.AddTarget("out", w, graph.WithProfile(video))
	require.NoError(t, err)
	require.NoError(t, g.Parse("color=black:s=320x180:d=3,format=yuv420p[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	require.NoError(t, g.Close())

	r := open(t, filepath.Join(dir, "video.mkv"))
	path := filepath.Join(dir, "movie.mkv")
	w, err = writer.Create(t.Context(), path, profile.OutputWithName("matroska"), writer.WithProfile(0, r.Streams()[0]), writer.WithProfile(1, text), writer.WithProfile(2, text))
	require.NoError(t, err)
	for stream := 1; stream <= 2; stream++ {
		sub := ff.NewSubtitle((start + second/2).Microseconds())
		require.NoError(t, sub.SetText("Hello", 0, 1000))
		f := frame.NewSubtitleFrame(stream, sub)
		require.NoError(t, w.Encode(f))
		require.NoError(t, f.Close())
	}
	shift := int64(start.Seconds() / r.Streams()[0].TimeBase().Float(1))
	require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
		p.SetPts(p.Pts() + shift)
		p.SetDts(p.Dts() + shift)
		return w.WritePacket(p)
	}, nil))
	require.NoError(t, w.Close())
	return open(t, path)
}

// A file's own subtitles are shown while it plays, at their times, and changed
func Test_Subtitles_play(t *testing.T) {
	r := forced(t, movie(t, 10*second), filepath.Join(t.TempDir(), "forced.mkv"), 1)
	var streams []int
	for i, s := range r.Streams() {
		if s.Type() == profile.Subtitle {
			streams = append(streams, i)
		}
	}
	require.Len(t, streams, 2)
	slices.Sort(streams)
	video, _ := r.FirstStream(profile.Video)
	require.InDelta(t, 10, r.StartTime(video).Seconds(), 0.01)

	p := newPlayer(t)
	_, err := play(t, p, r, streams[0])
	assert.ErrorIs(t, err, gomedia.ErrBadParameter, "there's no video or sound")
	require.Equal(t, player.NoSubtitles, p.Subtitles())

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- onMain(func() error { return p.Play(ctx, r) }) }()
	shown := func() bool {
		result := make(chan bool, 1)
		p.Do(func() {
			data, err := p.Pixels()
			result <- err == nil && len(data) > 0 && !box(data, 320).Empty()
		})
		return <-result
	}
	at := func(d time.Duration) {
		t.Helper()
		require.Eventually(t, func() bool { return p.Position() >= d }, 5*second, 2*time.Millisecond)
	}
	at(700 * time.Millisecond)
	assert.False(t, shown(), "they're not at first")
	p.Pause(true)
	p.Toggle()
	require.Eventually(t, shown, 5*second, 5*time.Millisecond, "while it's paused")
	assert.Equal(t, streams[1], p.Subtitles(), "the first is forced")
	p.Cycle()
	require.Eventually(t, shown, 5*second, 5*time.Millisecond)
	require.NoError(t, p.SetSubtitles(player.NoSubtitles))
	require.Eventually(t, func() bool { return !shown() }, 5*second, 5*time.Millisecond)
	require.NoError(t, p.SetSubtitles(streams[0]))
	require.Eventually(t, shown, 5*second, 5*time.Millisecond)
	p.Pause(false)
	for p.Position() < 1350*time.Millisecond {
		require.True(t, shown(), "it's shown until it ends")
		time.Sleep(10 * time.Millisecond)
	}
	at(1700 * time.Millisecond)
	assert.False(t, shown(), "it's ended")

	// They're there after a seek
	require.NoError(t, p.Seek(second))
	require.Eventually(t, shown, second/2, 5*time.Millisecond)
	require.NoError(t, <-done)
	assert.Equal(t, player.NoSubtitles, p.Subtitles(), "it's for what was playing")

	// From the start, when their stream is given
	require.NoError(t, r.Seek(t.Context(), video, 10*second))
	go func() { done <- onMain(func() error { return p.Play(ctx, r, video, streams[1]) }) }()
	at(0)
	require.Eventually(t, func() bool { return p.Subtitles() == streams[1] }, second, time.Millisecond)
	require.Eventually(t, shown, 2*second, 5*time.Millisecond)
	cancel()
	assert.ErrorIs(t, <-done, context.Canceled)
}

// Closed captions, which have no end until there's another, are shown from their start
func Test_Subtitles_captions(t *testing.T) {
	// "Hello" is shown once its eleven pairs have been sent, from one second, and cleared at two and a half. The last isn't kept.
	captions := write(t, "text.scc", "Scenarist_SCC V1.0\n\n00:00:01:00\t9420 9420 94ae 94ae 9470 9470 c8e5 ecec ef80 942f 942f\n\n00:00:02:15\t942c 942c\n\n00:00:02:25\t942c 942c\n")
	video := movie(t, 0)
	path := filepath.Join(t.TempDir(), "captions.mov")
	out, err := ff.AVFormat_create_file(path, nil)
	require.NoError(t, err)
	for i, r := range []*reader.Reader{video, captions} {
		s := ff.AVFormat_new_stream(out, nil)
		require.NoError(t, ff.AVCodec_parameters_copy(s.CodecPar(), r.Streams()[0].Par()))
		s.CodecPar().SetCodecTag(0)
		s.SetTimeBase(*r.Streams()[0].TimeBase())
		require.Equal(t, i, s.Index())
	}
	require.NoError(t, ff.AVFormat_write_header(out, nil))
	for i, r := range []*reader.Reader{video, captions} {
		require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
			if p.StreamIndex() != 0 {
				return nil
			}
			p.SetStreamIndex(i)
			ff.AVCodec_packet_rescale_ts(p, *r.Streams()[0].TimeBase(), out.Stream(i).TimeBase())
			return ff.AVFormat_interleaved_write_frame(out, p)
		}, nil))
	}
	require.NoError(t, ff.AVFormat_write_trailer(out))
	require.NoError(t, ff.AVFormat_close_writer(out))

	p := newPlayer(t)
	r := open(t, path)
	done := make(chan error, 1)
	go func() { done <- onMain(func() error { return p.Play(t.Context(), r, 0, 1) }) }()
	var first, last time.Duration
	for {
		result := make(chan bool, 1)
		p.Do(func() {
			data, err := p.Pixels()
			result <- err == nil && !box(data, 320).Empty()
		})
		select {
		case shown := <-result:
			if pos := p.Position(); shown {
				if first == 0 {
					first = pos
				}
				last = pos
			}
			time.Sleep(10 * time.Millisecond)
			continue
		case err := <-done:
			require.NoError(t, err)
		}
		break
	}
	// A busy machine sees them late, but never early
	assert.Greater(t, first, 1230*time.Millisecond, "it's shown when its pairs have been sent")
	assert.Less(t, first, 2*second, "it's shown before it ends")
	assert.Greater(t, last, 2300*time.Millisecond, "it's shown until it ends")
	assert.Less(t, last, 2900*time.Millisecond, "it's cleared")
}
