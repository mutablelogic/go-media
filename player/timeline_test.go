package player

import (
	"encoding/binary"
	"testing"
	"time"

	// Packages
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

////////////////////////////////////////////////////////////////////////////////
// SIMULATION

const (
	ms         = time.Millisecond
	testRate   = 10000 // samples a second, each of which is its media time plus one
	testSample = time.Second / testRate
	fps25      = 40 * ms
)

// fakeDevice takes sound in steps, by its own clock
type fakeDevice struct {
	step   time.Duration // how much it takes at a time
	speed  float64       // of its clock
	stuck  bool          // it doesn't take any
	paused bool
	data   []byte
	hears  []byte // what it took last
	since  time.Duration
}

func (d *fakeDevice) Put(data []byte) error { d.data = append(d.data, data...); return nil }
func (d *fakeDevice) Queued() (time.Duration, error) {
	return time.Duration(len(d.data)/8) * testSample, nil
}
func (d *fakeDevice) Clear() error            { d.data = nil; return nil }
func (d *fakeDevice) Pause(paused bool) error { d.paused = paused; return nil }
func (d *fakeDevice) Silence(v time.Duration) []byte {
	return make([]byte, max(1, v/testSample)*8)
}
func (d *fakeDevice) Trim(data []byte, v time.Duration) ([]byte, time.Duration) {
	n := min(int(v/testSample), len(data)/8)
	return data[n*8:], time.Duration(n) * testSample
}

func (d *fakeDevice) advance(v time.Duration) {
	if d.paused || d.stuck {
		return
	}
	d.since += time.Duration(float64(v) * d.speed)
	for d.since >= d.step || d.hears == nil {
		if d.hears != nil {
			d.since -= d.step
		}
		n := min(int(d.step/testSample)*8, len(d.data))
		d.hears = append([]byte{}, d.data[:n]...)
		d.data = d.data[n:]
	}
}

// heard returns the media time which is heard, or false for silence
func (d *fakeDevice) heard() (time.Duration, bool) {
	i := int(d.since/testSample) * 8
	if i+8 > len(d.hears) {
		return 0, false
	}
	v := int64(binary.LittleEndian.Uint64(d.hears[i:]))
	return time.Duration(v-1) * testSample, v > 0
}

// item is a picture, or some sound, in the order of a file. It arrives at a time, such
// as from a network.
type item struct {
	time, duration time.Duration
	sound          bool
	arrives        time.Duration
}

type shown struct {
	at, pic time.Duration
}

// sim plays items by steps of time, without waiting
type sim struct {
	*timeline
	t      *testing.T
	dev    *fakeDevice
	items  []item
	start  time.Time
	at     time.Duration
	seeks  int
	shown  []shown
	apart  []time.Duration // the picture's time less the sound's, whenever there's both
	done   bool
	silent time.Duration // how long nothing was heard, once it started
}

func newSim(t *testing.T, items []item) *sim {
	s := &sim{t: t, items: items, start: time.Unix(1000, 0), dev: &fakeDevice{step: 21 * ms, speed: 1}}
	s.timeline = newTimeline(func() {}, false)
	var video, audio bool
	for _, i := range items {
		video, audio = video || !i.sound, audio || i.sound
	}
	s.want(video, audio)
	return s
}

func (s *sim) now() time.Time { return s.start.Add(s.at) }

// add adds what there's room for
func (s *sim) add() {
	for len(s.items) > 0 && s.items[0].arrives <= s.at {
		i := s.items[0]
		s.mu.Lock()
		room := s.roomForPicture
		if i.sound {
			room = s.roomForSound
		}
		ok := s.target == nil && (room())
		s.blocked = 0
		if !ok {
			s.blocked = 1
		}
		s.mu.Unlock()
		if !ok {
			return
		}
		s.items = s.items[1:]
		if i.sound {
			var data []byte
			for d := time.Duration(0); d < i.duration; d += testSample {
				data = binary.LittleEndian.AppendUint64(data, uint64((i.time+d)/testSample)+1)
			}
			s.addSound(sound{time: i.time, duration: i.duration, data: data}, s.dev.Trim, s.now)
		} else {
			s.addPicture(&picture{time: i.time, duration: i.duration, size: 1}, s.now)
		}
	}
	if len(s.items) == 0 && !s.seeking() {
		s.end()
	}
}

// run plays for some time, or until it's finished
func (s *sim) run(d time.Duration) *sim {
	for end := s.at + d; s.at < end && !s.done; s.at += ms {
		s.add()
		if s.at%(10*ms) == 0 {
			var err error
			s.seeks, err = s.feed(s.dev, s.seeks, s.now())
			require.NoError(s.t, err)
		}
		s.dev.advance(ms)
		pic, wait, finished := s.next(s.now())
		assert.True(s.t, wait >= 0 && wait <= maxWait, wait)
		if pic != nil {
			s.shown = append(s.shown, shown{s.at, pic.time})
		}
		if heard, ok := s.dev.heard(); ok && len(s.shown) > 0 && len(s.pictures) > 0 {
			s.apart = append(s.apart, s.shown[len(s.shown)-1].pic-heard)
		} else if !ok && s.started {
			s.silent += ms
		}
		s.done = finished
	}
	return s
}

// together checks that a picture is shown from when its sound is heard, until the next
func (s *sim) together(early, late time.Duration) {
	s.t.Helper()
	require.NotEmpty(s.t, s.apart)
	least, most := s.apart[0], s.apart[0]
	for _, d := range s.apart {
		least, most = min(least, d), max(most, d)
	}
	assert.LessOrEqual(s.t, most, early, "a picture is early")
	assert.GreaterOrEqual(s.t, least, -fps25-late, "a picture is late")
}

// all checks that the pictures are shown once each, in order, from some time on
func (s *sim) all(from, to time.Duration) {
	s.t.Helper()
	want := from
	for _, p := range s.shown {
		require.Equal(s.t, want, p.pic, "at %v", p.at)
		want += fps25
	}
	assert.Equal(s.t, to, want)
}

// media returns pictures at 25 a second, and sound which is stored some time after them
func media(pictures, sounds [2]time.Duration, after time.Duration) (items []item) {
	const chunk = 20 * ms
	p, s := pictures[0], sounds[0]
	for p < pictures[1] || s < sounds[1] {
		if p < pictures[1] && (s >= sounds[1] || p <= s+after) {
			items = append(items, item{time: p, duration: fps25})
			p += fps25
		} else {
			items = append(items, item{time: s, duration: chunk, sound: true})
			s += chunk
		}
	}
	return items
}

func span(from, to time.Duration) [2]time.Duration { return [2]time.Duration{from, to} }

////////////////////////////////////////////////////////////////////////////////
// TESTS

// Pictures are shown with their sound, whatever the device
func Test_Together(t *testing.T) {
	for _, test := range []struct {
		name  string
		step  time.Duration
		speed float64
		after time.Duration
	}{
		{"steps", 21 * ms, 1, 0},
		{"long steps", 100 * ms, 1, 0},
		{"fast device", 21 * ms, 1.01, 0},
		{"slow device", 21 * ms, 0.99, 0},
		{"sound is stored later", 21 * ms, 1, time.Second},
		{"sound is stored earlier", 21 * ms, 1, -3 * time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newSim(t, media(span(0, 20*time.Second), span(0, 20*time.Second), test.after))
			s.dev.step, s.dev.speed = test.step, test.speed
			s.run(time.Minute)
			assert.True(t, s.done)
			s.all(0, 20*time.Second)
			s.together(25*ms, 25*ms)
			assert.InDelta(t, 20/test.speed, s.at.Seconds(), 0.2)
			assert.Less(t, s.silent, 50*ms)
		})
	}
}

// It goes on without the one which ends first, or starts later, and in a gap
func Test_Apart(t *testing.T) {
	second := time.Second
	gap := append(media(span(0, 5*second), span(0, 5*second), 0), media(span(5*second, 7*second), span(0, 0), 0)...)
	gap = append(gap, media(span(7*second, 10*second), span(7*second, 10*second), 0)...)
	for _, test := range []struct {
		name   string
		items  []item
		length time.Duration
		silent float64
	}{
		{"sound ends first", media(span(0, 10*second), span(0, 2*second), 0), 10 * second, 8},
		{"sound starts later", media(span(0, 10*second), span(6*second, 10*second), 0), 10 * second, 6},
		{"sound is missing", gap, 10 * second, 2},
		{"no sound", media(span(0, 5*second), span(0, 0), 0), 5 * second, 5},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newSim(t, test.items).run(time.Minute)
			assert.True(t, s.done)
			s.all(0, test.length)
			assert.InDelta(t, test.length.Seconds(), s.at.Seconds(), 0.35)
			assert.InDelta(t, test.silent, s.silent.Seconds(), 0.35)
			if len(s.apart) > 0 {
				s.together(25*ms, 25*ms)
			}
		})
	}
	t.Run("pictures end first", func(t *testing.T) {
		s := newSim(t, media(span(0, 2*second), span(0, 10*second), 0)).run(time.Minute)
		assert.True(t, s.done)
		s.all(0, 2*second)
		assert.InDelta(t, 10, s.at.Seconds(), 0.3)
		assert.Less(t, s.silent, 50*ms)
	})
	t.Run("no pictures", func(t *testing.T) {
		s := newSim(t, media(span(0, 0), span(3*second, 5*second), 0)).run(time.Minute)
		assert.True(t, s.done)
		assert.True(t, s.soundOnly())
		assert.InDelta(t, 2, s.at.Seconds(), 0.3)
		assert.Equal(t, 5*second, s.pos(s.now()))
	})
}

// A slow network holds it, and nothing is lost
func Test_Stall(t *testing.T) {
	for _, sound := range []time.Duration{0, 10 * time.Second} {
		items := media(span(0, 10*time.Second), span(0, sound), 0)
		for i := range items {
			if items[i].time >= 5*time.Second {
				items[i].arrives = 8 * time.Second
			}
		}
		s := newSim(t, items).run(time.Minute)
		assert.True(t, s.done)
		s.all(0, 10*time.Second)
		assert.InDelta(t, 13, s.at.Seconds(), 0.3)
		if sound > 0 {
			s.together(50*ms, 50*ms)
		}
	}
}

// Pictures which are too late aren't shown when there's a later one
func Test_Late(t *testing.T) {
	s := newSim(t, media(span(0, 10*time.Second), span(0, 0), 0)).run(time.Second)
	n := len(s.shown)
	s.at += 200 * ms // the main thread was held
	s.run(ms)
	require.Len(t, s.shown, n+1)
	assert.InDelta(t, 1.2, s.shown[n].pic.Seconds(), 0.05)
}

func Test_Device_stuck(t *testing.T) {
	s := newSim(t, media(span(0, 10*time.Second), span(0, 10*time.Second), 0)).run(2 * time.Second)
	s.dev.stuck = true
	s.run(2 * time.Second)
	assert.InDelta(t, 2, s.pos(s.now()).Seconds(), 0.3)
	s.dev.stuck = false
	s.run(time.Minute)
	assert.True(t, s.done)
	s.all(0, 10*time.Second)
}

func Test_Pause(t *testing.T) {
	s := newSim(t, media(span(0, 5*time.Second), span(0, 5*time.Second), 0)).run(2 * time.Second)
	s.pause(true, s.now())
	pos, n := s.pos(s.now()), len(s.shown)
	assert.InDelta(t, 2, pos.Seconds(), 0.1)
	s.run(3 * time.Second)
	assert.Equal(t, pos, s.pos(s.now()))
	assert.Len(t, s.shown, n)
	assert.True(t, s.dev.paused)
	s.pause(false, s.now())
	s.run(time.Minute)
	assert.True(t, s.done)
	s.all(0, 5*time.Second)
	s.together(25*ms, 25*ms)
	assert.InDelta(t, 8, s.at.Seconds(), 0.3)
}

// A seek plays from there, though what's added starts before it
func Test_Seek(t *testing.T) {
	for _, paused := range []bool{false, true} {
		s := newSim(t, media(span(0, 20*time.Second), span(0, 20*time.Second), 0)).run(2 * time.Second)
		if paused {
			s.pause(true, s.now())
		}
		s.seek(5 * time.Second)
		s.seek(10*time.Second + 10*ms) // the last is the one which is done
		assert.True(t, s.seeking())
		assert.Equal(t, 10*time.Second+10*ms, s.pos(s.now()))
		s.run(100 * ms)
		d, ok := s.waitSeek()
		require.True(t, ok)
		s.items = media(span(8*time.Second, 20*time.Second), span(8*time.Second, 20*time.Second), 0)
		s.sought(d, true)
		s.shown, s.apart, s.dev.hears, s.silent = nil, nil, nil, 0
		s.run(500 * ms)
		if paused {
			// Its picture is shown
			require.Len(t, s.shown, 1)
			assert.Equal(t, 10*time.Second, s.shown[0].pic)
			s.pause(false, s.now())
		}
		s.run(time.Minute)
		assert.True(t, s.done)
		s.all(10*time.Second, 20*time.Second)
		s.together(25*ms, 25*ms)
	}
}

// A seek past the end finishes, and one from the end goes back
func Test_Seek_end(t *testing.T) {
	s := newSim(t, media(span(0, 2*time.Second), span(0, 2*time.Second), 0)).run(1900 * ms)
	assert.True(t, s.ended)
	s.seek(0)
	d, _ := s.waitSeek()
	s.items = media(span(0, 2*time.Second), span(0, 2*time.Second), 0)
	s.sought(d, true)
	s.run(500 * ms)
	assert.InDelta(t, 0.5, s.pos(s.now()).Seconds(), 0.1)
	s.seek(5 * time.Second)
	d, _ = s.waitSeek()
	s.items = media(span(time.Second, 2*time.Second), span(time.Second, 2*time.Second), 0)
	s.sought(d, true)
	s.run(time.Second)
	assert.True(t, s.done)
}

// Without knowing what there is, such as from a graph, it waits a little for the other
func Test_Unknown(t *testing.T) {
	s := newSim(t, media(span(0, 2*time.Second), span(0, 0), 0))
	s.known, s.wantVideo = false, false
	s.run(time.Minute)
	assert.True(t, s.done)
	s.all(0, 2*time.Second)
	assert.InDelta(t, 2.1, s.at.Seconds(), 0.25)

	for _, after := range []time.Duration{0, 500 * ms, -time.Second} {
		s = newSim(t, media(span(0, 5*time.Second), span(0, 5*time.Second), after))
		s.known, s.wantVideo, s.wantAudio = false, false, false
		s.run(time.Minute)
		assert.True(t, s.done)
		s.all(0, 5*time.Second)
		s.together(25*ms, 25*ms)
		assert.InDelta(t, 5, s.at.Seconds(), 0.4)
	}
}

// Nothing to play finishes, and what waits for room lets go
func Test_Stop(t *testing.T) {
	s := newSim(t, nil).run(time.Second)
	assert.True(t, s.done)

	s = newSim(t, nil)
	s.want(true, false)
	added := make(chan int)
	go func() {
		n := 0
		for s.addPicture(&picture{time: time.Duration(n) * fps25, duration: fps25}, time.Now) {
			n++
		}
		added <- n
	}()
	time.Sleep(20 * ms)
	s.stop()
	assert.Equal(t, maxPictures, <-added)
}

// A seek which is asked for just as the last is added isn't the end
func Test_Seek_ending(t *testing.T) {
	tl := newTimeline(func() {}, false)
	tl.want(true, true)
	tl.seek(5 * time.Second)
	tl.end()
	d, ok := tl.waitSeek()
	assert.True(t, ok)
	tl.sought(d, true)
	_, _, finished := tl.next(time.Now())
	assert.False(t, finished)
	tl.end()
	_, _, finished = tl.next(time.Now())
	assert.True(t, finished)
}
