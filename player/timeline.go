package player

import (
	"sync"
	"time"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// timeline has the pictures and sound which are waiting to be played, and says when each
// is. A program's goroutine adds them, which waits while there are enough, another gives
// the sound to a device, and the main thread takes the pictures. It doesn't use SDL or
// FFmpeg, and is given the time, so it's tested without them.
type timeline struct {
	mu   sync.Mutex
	room *sync.Cond // there may be room, or something changed
	wake func()     // wakes the main thread

	// What there is to play. When it isn't known, it's from what's added
	known                bool
	wantVideo, wantAudio bool

	pictures   []*picture
	size       int           // bytes of pictures
	pictureEnd time.Duration // the end of the last one added
	sounds     []sound
	waiting    time.Duration // length of sounds
	soundEnd   time.Duration // the end of the last one added
	seen       bool          // there's been a picture or sound since the start, or a seek
	since      time.Time     // when the first was added
	blocked    int           // how many are waiting for room

	// The device's sound
	given    time.Duration // the end of the sound it's been given
	taken    time.Duration // the end of what it's taken of that
	queued   time.Duration // what it hasn't taken
	anchored bool          // given and taken are known

	clock   clock
	started bool // the clock has a position
	paused  bool
	ended   bool // no more is added
	stopped bool

	// Seeking
	seeks   int            // how many there have been
	target  *time.Duration // it's asked for, and hasn't been done
	from    time.Duration  // what ends before it isn't played
	lastPos time.Duration  // the position when it was last looked at
}

// picture is a picture which is waiting
type picture struct {
	time, duration time.Duration
	size           int
	image          *surface
}

// sound is some sound which is waiting
type sound struct {
	time, duration time.Duration
	data           []byte
}

// device plays sound. SDL's is used from any goroutine.
type device interface {
	Put(data []byte) error
	Queued() (time.Duration, error) // What it hasn't taken
	Clear() error
	Pause(paused bool) error
	Silence(d time.Duration) []byte                            // At least one sample, when it isn't zero
	Trim(data []byte, d time.Duration) ([]byte, time.Duration) // Without the start, and how much that was
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// How much sound a device is given ahead, which is more than it takes at a time
	soundLead = 300 * time.Millisecond

	// Playing starts with this much sound
	soundStart = 200 * time.Millisecond

	// How much sound waits, and how much does while there's no picture for it, as a file
	// may have its pictures and sound some way apart
	maxSound      = time.Second
	maxSoundAhead = 10 * time.Second

	// How many pictures wait, and how far they go while there's no sound for them
	minPictures     = 3
	maxPictures     = 8
	maxPictureSize  = 256 << 20
	maxPictureAhead = 3 * time.Second
	maxPictureBytes = 512 << 20

	// How long to wait for the other of the picture and sound, when it isn't known
	// whether there is one
	startWait = 300 * time.Millisecond

	// A gap in the sound which is less is from rounding
	soundGap = 20 * time.Millisecond

	// What a device may never take
	soundKept = 5 * time.Millisecond

	// The longest time before the main thread looks again
	maxWait = 100 * time.Millisecond
)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func newTimeline(wake func(), paused bool) *timeline {
	t := &timeline{wake: wake, paused: paused}
	t.room = sync.NewCond(&t.mu)
	t.clock.stopped = paused
	return t
}

// want says what there is to play
func (t *timeline) want(video, audio bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.known, t.wantVideo, t.wantAudio = true, video, audio
}

// end says that no more is added, unless there's a seek, or is one to do
func (t *timeline) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ended = t.target == nil
	t.wake()
}

// stop lets go of everything, and of what's waiting for room
func (t *timeline) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	t.clear()
	t.room.Broadcast()
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - ADDING

// addPicture adds a picture, once there's room. It's released, and false is returned,
// when it isn't wanted.
func (t *timeline) addPicture(p *picture, now func() time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.known {
		t.wantVideo = true
	}
	if !t.wait(t.roomForPicture) || (t.from > 0 && p.time+p.duration <= t.from) {
		p.image.Close()
		return false
	}
	t.see(now)
	if len(t.pictures) == 0 || !t.started {
		t.wake()
	}
	t.pictures = append(t.pictures, p)
	t.size += p.size
	t.pictureEnd = p.time + p.duration
	return true
}

// addSound adds some sound, once there's room, and returns false when it isn't wanted
func (t *timeline) addSound(s sound, trim func([]byte, time.Duration) ([]byte, time.Duration), now func() time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.known {
		t.wantAudio = true
	}
	if !t.wait(t.roomForSound) {
		return false
	}
	if t.from > s.time {
		var d time.Duration
		s.data, d = trim(s.data, t.from-s.time)
		s.time, s.duration = s.time+d, s.duration-d
	}
	if len(s.data) == 0 {
		return false
	}
	t.see(now)
	t.sounds = append(t.sounds, s)
	t.waiting += s.duration
	t.soundEnd = s.time + s.duration
	return true
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - PLAYING

// next returns the picture to show, or nil when that hasn't changed, how long until
// there's another, and whether everything has been played
func (t *timeline) next(now time.Time) (p *picture, wait time.Duration, finished bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return nil, 0, true
	}
	if !t.start(now) {
		return nil, startWait / 10, t.ended && !t.seen && t.target == nil
	}

	// Those which are late aren't shown when there's a later one to show
	pos := t.position(now)
	t.lastPos = pos
	for len(t.pictures) > 0 && t.pictures[0].time <= pos {
		if p != nil {
			p.image.Close()
		}
		p = t.pictures[0]
		t.pictures = t.pictures[1:]
		t.size -= p.size
	}
	if p != nil {
		t.room.Broadcast()
	}
	if len(t.pictures) > 0 {
		wait = t.pictures[0].time - pos
	} else {
		wait = max(0, t.limit()-pos)
		finished = t.ended && len(t.sounds) == 0 && t.queued == 0 && wait == 0 && !t.paused
	}
	if t.paused || wait == 0 {
		wait = maxWait
	}
	return p, min(wait, maxWait), finished
}

// feed gives a device the sound it needs, and keeps the clock with it. It's called more
// often than the device takes sound. seeks is how many seeks there had been at the last
// call, and is returned for the next.
func (t *timeline) feed(d device, seeks int, now time.Time) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return seeks, nil
	}
	if seeks != t.seeks {
		if err := d.Clear(); err != nil {
			return seeks, err
		}
		seeks = t.seeks
	}
	playing := t.start(now) && !t.paused
	if err := d.Pause(!playing); err != nil || !playing {
		return seeks, err
	}
	queued, err := d.Queued()
	if err != nil {
		return seeks, err
	}
	t.heard(queued, now)

	for t.queued < soundLead && len(t.sounds) > 0 {
		s := t.sounds[0]
		pos := t.position(now)
		if !t.anchored {
			// What it's given is heard now. When it's late, such as from a slow network,
			// go back to it
			if s.time < pos {
				pos = s.time
				t.clock.set(pos, now)
			}
			t.given, t.taken, t.anchored = pos, pos, true
		}
		if gap := s.time - t.given; gap > soundGap || (gap > 0 && t.queued == 0) {
			gap = min(gap, soundLead-t.queued)
			if err := d.Put(d.Silence(gap)); err != nil {
				return seeks, err
			}
			t.given += gap
			t.queued += gap
			if t.queued >= soundLead {
				break
			}
		}
		if err := d.Put(s.data); err != nil {
			return seeks, err
		}
		t.given = s.time + s.duration
		t.queued += s.duration
		t.sounds = t.sounds[1:]
		t.waiting -= s.duration
		t.room.Broadcast()
	}
	if t.anchored {
		t.taken = t.given - t.queued
	}
	return seeks, nil
}

// pause stops the clock, or lets it go on
func (t *timeline) pause(paused bool, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.started {
		t.clock.set(t.position(now), now)
	}
	t.paused = paused
	t.clock.stop(paused, now)
	t.wake()
}

// pos returns the position which is playing, or which there's a seek to
func (t *timeline) pos(now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.started && !t.stopped {
		t.lastPos = t.position(now)
	}
	return t.lastPos
}

// soundOnly returns whether it's playing sound, without pictures
func (t *timeline) soundOnly() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.started && !t.wantVideo
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - SEEKING

// seek asks for a position, and lets go of what's waiting
func (t *timeline) seek(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clear()
	t.target, t.lastPos, t.ended = &d, d, false
	t.seeks++
	t.started, t.anchored, t.seen = false, false, false
	t.room.Broadcast()
	t.wake()
}

// seeking returns whether there's a seek to do
func (t *timeline) seeking() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.target != nil
}

// waitSeek waits for a seek, and returns false when it's stopped
func (t *timeline) waitSeek() (time.Duration, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for t.target == nil && !t.stopped {
		t.room.Wait()
	}
	if t.stopped {
		return 0, false
	}
	return *t.target, true
}

// sought says that a seek has been done, or that it couldn't be, unless there's been
// another since
func (t *timeline) sought(d time.Duration, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.target == nil || *t.target != d {
		return
	}
	t.target, t.from = nil, 0
	if ok {
		t.from = d
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// clear releases what's waiting
func (t *timeline) clear() {
	for _, p := range t.pictures {
		p.image.Close()
	}
	t.pictures, t.sounds = nil, nil
	t.size, t.waiting, t.queued = 0, 0, 0
	t.pictureEnd, t.soundEnd = 0, 0
}

// see notes when the first picture or sound was added
func (t *timeline) see(now func() time.Time) {
	if !t.seen {
		t.seen, t.since = true, now()
	}
}

// wait waits for room, and returns false when what's to be added isn't wanted
func (t *timeline) wait(room func() bool) bool {
	seeks := t.seeks
	for !t.stopped && t.target == nil && seeks == t.seeks {
		if room() {
			return true
		}
		t.blocked++
		if !t.started {
			t.wake()
		}
		t.room.Wait()
		t.blocked--
	}
	return false
}

func (t *timeline) roomForPicture() bool {
	if n := len(t.pictures); n < minPictures || (n < maxPictures && t.size < maxPictureSize) {
		return true
	}

	// There's no sound for them yet. When that's some way behind, there may be none.
	end := t.pictures[0].time
	if t.waiting > 0 || t.anchored {
		end = max(t.soundEnd, t.given)
	}
	maybe := t.wantAudio || (!t.known && !t.started)
	return maybe && t.waiting+t.queued < soundStart && t.pictureEnd-end < maxPictureAhead && t.size < maxPictureBytes
}

func (t *timeline) roomForSound() bool {
	most := maxSound
	if t.wantVideo && len(t.pictures) == 0 {
		most = maxSoundAhead
	}
	return t.waiting < most
}

// start starts the clock when there's enough to play, and returns whether it has
func (t *timeline) start(now time.Time) bool {
	if t.started || t.target != nil || len(t.pictures)+len(t.sounds) == 0 {
		return t.started
	}
	enough := (!t.wantVideo || len(t.pictures) > 0) && (!t.wantAudio || t.waiting >= soundStart)
	if !t.known && !(t.wantVideo && t.wantAudio) && now.Sub(t.since) < startWait {
		enough = false
	}
	if !enough && !t.ended && t.blocked == 0 {
		return false
	}
	var at time.Duration
	switch {
	case len(t.sounds) == 0 || (t.paused && len(t.pictures) > 0):
		at = t.pictures[0].time
	case len(t.pictures) == 0:
		at = t.sounds[0].time
	default:
		at = min(t.pictures[0].time, t.sounds[0].time)
	}
	t.clock.set(at, now)
	t.started = true
	t.wake()
	return true
}

// position returns the clock's position, which waits at the end of what there is to
// play, such as for a slow network
func (t *timeline) position(now time.Time) time.Duration {
	pos := t.clock.time(now)
	if limit := t.limit(); pos > limit {
		pos = limit
		t.clock.set(pos, now)
	}
	return pos
}

// limit returns the end of what there is to play
func (t *timeline) limit() time.Duration {
	limit := max(t.pictureEnd, t.soundEnd)
	if t.pictureEnd == 0 && t.soundEnd != 0 {
		limit = t.soundEnd
	} else if t.soundEnd == 0 && t.pictureEnd != 0 {
		limit = t.pictureEnd
	}
	return limit
}

// heard takes what a device hasn't taken yet
func (t *timeline) heard(queued time.Duration, now time.Time) {
	// Converting the sample rate keeps a few samples until there are more
	if queued < soundKept {
		queued = 0
	}
	t.queued = queued
	if !t.anchored {
		return
	}
	taken := t.given - queued
	if taken != t.taken {
		t.clock.correct(t.taken, taken, now)
		t.taken = taken
	} else if queued > 0 && t.clock.time(now) > taken+maxDrift {
		// It isn't taking any
		t.clock.set(taken, now)
	}
	if queued == 0 {
		t.anchored = false
	}
}
