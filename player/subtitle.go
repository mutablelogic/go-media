package player

import (
	"bytes"
	"cmp"
	"compress/flate"
	"image"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// subtitles has the subtitles which there are to choose from, which are added by any
// goroutine. An overlay draws them.
type subtitles struct {
	mu     sync.Mutex
	tracks map[int]*track // by stream, or below NoSubtitles for those which were loaded
	shown  int            // or NoSubtitles
	last   int            // what to show again, or NoSubtitles
	fonts  [][]byte
}

// track is one stream of subtitles
type track struct {
	header string        // the styles of its text
	texts  []numbered    // which have an end, and can be shown together
	have   map[text]bool // those there are, as they're read again after a seek

	captions []*caption // in order
	latest   *caption   // the last which was read
	size     int        // bytes of captions
}

// text is a line of ASS, without the first field, which is its number
type text struct {
	start, end time.Duration
	line       string
}

// numbered is a text with its number, by which libass orders those which overlap
type numbered struct {
	text
	number string
}

// caption is a subtitle's pictures, or its text when that has no end. It's shown until the
// next caption, which may have neither.
type caption struct {
	start, end    time.Duration
	width, height int // of the video which they're positioned in, or zeros
	rects         []bitmap
	line          string
}

// bitmap is a picture, whose pixels are indexes of a palette
type bitmap struct {
	rect    image.Rectangle
	pixels  []byte // compressed
	palette []uint32
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// NoSubtitles is for SetSubtitles to not show any
const NoSubtitles = -1

// plainText escapes text which isn't ASS
var plainText = strings.NewReplacer("\\", "\\\u2060", "{", "\\{{}", "\r\n", "\\N", "\n", "\\N")

const (
	// The end of a subtitle which is shown until the next one
	noEnd = time.Duration(math.MaxInt64)

	// How many bytes of captions are kept of each stream, once they've been shown
	maxCaptionSize = 4 << 20
)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func newSubtitles() *subtitles {
	return &subtitles{tracks: make(map[int]*track), shown: NoSubtitles, last: NoSubtitles}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - CHOOSING

// play adds a reader's streams, which are shown when one is chosen, and otherwise best is
// what's shown first
func (s *subtitles) play(streams []int, chosen, best int, fonts [][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, stream := range streams {
		s.track(stream)
	}
	s.fonts = append(s.fonts, fonts...)
	if chosen != NoSubtitles {
		s.shown, s.last = chosen, chosen
	} else if s.last == NoSubtitles {
		s.last = best
	}
}

// load adds subtitles which have all been read, shows them, and returns what they're
// chosen by
func (s *subtitles) load(from *subtitles, stream int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := NoSubtitles - 1
	for s.tracks[id] != nil {
		id--
	}
	s.tracks[id] = from.tracks[stream]
	s.fonts = append(s.fonts, from.fonts...)
	s.shown, s.last = id, id
	return id
}

func (s *subtitles) choose(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == NoSubtitles {
		s.shown = id
		return nil
	} else if s.tracks[id] == nil {
		return gomedia.ErrNotFound.Withf("subtitles %d", id)
	}
	s.shown, s.last = id, id
	return nil
}

func (s *subtitles) chosen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shown
}

// toggle hides the subtitles, or shows the last which were
func (s *subtitles) toggle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shown != NoSubtitles {
		s.shown = NoSubtitles
	} else if s.last != NoSubtitles {
		s.shown = s.last
	} else {
		s.next()
	}
}

// cycle shows the next subtitles
func (s *subtitles) cycle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next()
}

// next shows the next subtitles, which are those which were loaded and then the streams.
// The lock is held.
func (s *subtitles) next() {
	ids := slices.SortedFunc(maps.Keys(s.tracks), func(a, b int) int {
		if a < 0 && b < 0 {
			return cmp.Compare(b, a)
		}
		return cmp.Compare(a, b)
	})
	if len(ids) > 0 {
		// It's the first when there's none
		s.shown = ids[(slices.Index(ids, s.shown)+1)%len(ids)]
		s.last = s.shown
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - ADDING

// track returns the track of a stream. The lock is held.
func (s *subtitles) track(stream int) *track {
	t := s.tracks[stream]
	if t == nil {
		t = &track{have: make(map[text]bool)}
		s.tracks[stream] = t
	}
	return t
}

// add copies a subtitle of a stream, whose position zero is at start, and lets go of
// pictures which were shown before pos. One without a time is left out.
func (s *subtitles) add(f *frame.SubtitleFrame, start, pos time.Duration) error {
	at, ok := f.Time()
	if !ok || f.Stream() < 0 {
		return nil
	}
	at -= start
	end := noEnd
	if d, ok := f.Duration(); ok {
		end = at + d
	}
	c := &caption{start: at, end: end}
	c.width, c.height = f.Size()
	var lines []numbered
	for _, rect := range f.Rects() {
		switch rect.Type() {
		case ff.SUBTITLE_BITMAP:
			if b, ok, err := newBitmap(rect); err != nil {
				return err
			} else if ok {
				c.rects = append(c.rects, b)
			}
		case ff.SUBTITLE_ASS:
			if number, line, ok := strings.Cut(rect.Text(), ","); ok {
				lines = append(lines, numbered{text{at, end, line}, number})
			}
		case ff.SUBTITLE_TEXT:
			lines = append(lines, numbered{text{at, end, "0,Default,,0,0,0,," + plainText.Replace(rect.Text())}, "0"})
		}
	}

	if len(lines) > 0 && f.EndDisplayTime() <= f.StartDisplayTime() {
		// Unlike one which is until the next, it has an end, so it isn't shown
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.track(f.Stream())
	if f.Header() != "" {
		t.header = f.Header()
	}
	if len(lines) > 0 && end == noEnd {
		// Closed captions are changed as they're read, so it's the last which counts
		c.line = lines[len(lines)-1].line
	} else {
		for _, line := range lines {
			t.addText(line)
		}
	}
	if len(lines) == 0 || end == noEnd || len(t.captions) > 0 {
		// It may have nothing, to end the one before it
		t.addCaption(c, pos)
	}
	return nil
}

// sought is called when a reader goes elsewhere, having read as far as end. What clears a
// stream's last caption may not have been read, so that isn't shown after there.
func (s *subtitles) sought(end time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for stream, t := range s.tracks {
		if stream >= 0 && t.latest != nil {
			t.latest.end = min(t.latest.end, max(end, t.latest.start))
			t.latest = nil
		}
	}
}

func (t *track) addText(v numbered) {
	if !t.have[v.text] {
		t.have[v.text] = true
		t.texts = append(t.texts, v)
	}
}

func (t *track) addCaption(c *caption, pos time.Duration) {
	i, exists := slices.BinarySearchFunc(t.captions, c.start, func(c *caption, at time.Duration) int { return cmp.Compare(c.start, at) })
	if exists {
		t.size -= t.captions[i].size()
		t.captions[i] = c
	} else {
		t.captions = slices.Insert(t.captions, i, c)
	}
	t.latest = c
	t.size += c.size()
	for t.size > maxCaptionSize && len(t.captions) > 1 && t.captions[1].start <= pos {
		t.size -= t.captions[0].size()
		t.captions = slices.Delete(t.captions, 0, 1)
	}
}

// caption returns the caption at a position, or nil
func (t *track) caption(pos time.Duration) *caption {
	i, exists := slices.BinarySearchFunc(t.captions, pos, func(c *caption, at time.Duration) int { return cmp.Compare(c.start, at) })
	if !exists {
		i--
	}
	if i < 0 || pos >= t.captions[i].end || (len(t.captions[i].rects) == 0 && t.captions[i].line == "") {
		return nil
	}
	return t.captions[i]
}

func (c *caption) size() (n int) {
	n = len(c.line)
	for _, b := range c.rects {
		n += len(b.pixels)
	}
	return n
}

// newBitmap copies a picture, and returns false when it has no pixels
func newBitmap(rect *ff.AVSubtitleRect) (b bitmap, ok bool, err error) {
	w, h, data, stride := rect.Width(), rect.Height(), rect.Data(0), rect.Linesize(0)
	b.palette = rect.Palette()
	if w <= 0 || h <= 0 || stride < w || len(data) < stride*h || len(b.palette) == 0 {
		return b, false, nil
	}
	b.rect = image.Rect(rect.X(), rect.Y(), rect.X()+w, rect.Y()+h)

	// They're mostly the same, so a film's are small
	var buf bytes.Buffer
	z, err := flate.NewWriter(&buf, flate.BestSpeed)
	if err != nil {
		return b, false, err
	}
	for y := range h {
		if _, err := z.Write(data[y*stride:][:w]); err != nil {
			return b, false, err
		}
	}
	if err := z.Close(); err != nil {
		return b, false, err
	}
	b.pixels = buf.Bytes()
	return b, true, nil
}

// draw draws the picture into RGBA, whose colors are multiplied by their alpha
func (b *bitmap) draw(dst *image.RGBA) error {
	w, h := b.rect.Dx(), b.rect.Dy()
	pixels := make([]byte, w*h)
	if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(b.pixels)), pixels); err != nil {
		return err
	}
	for y := range h {
		row := dst.Pix[dst.PixOffset(b.rect.Min.X, b.rect.Min.Y+y):]
		for x, index := range pixels[y*w:][:w] {
			if int(index) < len(b.palette) {
				c := b.palette[index]
				over(row[x*4:x*4+4], uint32(uint8(c>>16)), uint32(uint8(c>>8)), uint32(uint8(c)), c>>24)
			}
		}
	}
	return nil
}

// over draws a color over a pixel, whose own is multiplied by its alpha
func over(dst []byte, r, g, b, a uint32) {
	if a == 0 {
		return
	}
	under := 255 - a
	dst[0] = uint8((r*a + uint32(dst[0])*under + 127) / 255)
	dst[1] = uint8((g*a + uint32(dst[1])*under + 127) / 255)
	dst[2] = uint8((b*a + uint32(dst[2])*under + 127) / 255)
	dst[3] = uint8((255*a + uint32(dst[3])*under + 127) / 255)
}
