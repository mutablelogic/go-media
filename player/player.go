// Package player plays audio and video in a window and through the speakers, with SDL 3,
// which has to be installed.
//
// The operating system only allows windows on the program's main thread, so call New,
// Run, Play and Close from the function main, not from another goroutine. Importing the
// package keeps main on that thread. The other methods are called from any goroutine.
//
// While it plays, these work in its window:
//
//   - Space pauses, and goes on
//   - The left and right arrows go back and forward ten seconds, when playing a reader
//   - The up and down arrows, or the mouse's wheel, change the volume
//   - S shows the subtitles, or hides them, and with shift shows the next ones
//   - F, or a double click, fills the display, and F or Escape goes back
//   - Q, or closing the window, stops
package player

import (
	"context"
	"errors"
	"io"
	"runtime"
	"slices"
	"sync"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	sdl "github.com/mutablelogic/go-media/sys/sdl3"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Player plays frames in a window. There's one at a time in a program.
type Player struct {
	screen *screen
	event  sdl.SDL_EventType // wakes the main thread
	subsFn func(int)         // called when a key changes the subtitles, or nil
	silent error             // why there's no sound, which is only an error when there's some to play

	mu       sync.Mutex
	run      *run     // what's playing, if anything
	todo     []func() // for the main thread
	paused   bool
	volume   float64
	position time.Duration
	subs     *subtitles // of what's playing, or is played next
}

// run is what one call to Run or Play has
type run struct {
	*timeline
	ctx       context.Context
	speaker   speaker
	silent    error
	converter converter
	subs      *subtitles

	// Frames are added by one goroutine at a time
	add          sync.Mutex
	video, audio int           // the streams which are played, or -1 until there's a frame
	pictureEnd   time.Duration // when the last frames ended, for one without a time
	soundEnd     time.Duration

	// For a reader
	seekable bool
	duration time.Duration
	start    time.Duration // the reader's time of position zero
	mirrored bool
	angle    int

	// Its subtitles: the streams which can be shown, the one which is asked for, and the
	// best one, or NoSubtitles
	texts          []int
	text, bestText int
	fonts          [][]byte
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// How far an arrow key goes
	seekStep   = 10 * time.Second
	volumeStep = 0.1

	// How often the speakers are given sound
	feedInterval = 10 * time.Millisecond

	// How often subtitles are drawn at least, as some move
	subtitleInterval = 40 * time.Millisecond
)

var (
	mainThread sdl.SDL_ThreadID

	// There's one player, as SDL has one set of events
	open   *Player
	openMu sync.Mutex
)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// Packages are initialized on the main thread, and the lock stays with the goroutine which
// runs main
func init() {
	runtime.LockOSThread()
	mainThread = sdl.SDL_GetCurrentThreadID()
}

// New returns a player, whose window is shown once there's something to play. Close it
// afterwards. It's called from the function main.
func New(opt ...Opt) (*Player, error) {
	o := opts{title: "Player", volume: 1}
	for _, fn := range opt {
		if err := fn(&o); err != nil {
			return nil, err
		}
	}
	if err := onMain(); err != nil {
		return nil, err
	}
	openMu.Lock()
	defer openMu.Unlock()
	if open != nil {
		return nil, gomedia.ErrBadParameter.With("there's already a player")
	}

	// Signals are for the program, rather than closing the window, which is one event, or
	// the other would stop what's played next. It's an error when the environment has these,
	// which is then used.
	_ = sdl.SDL_SetHint(sdl.SDL_HINT_NO_SIGNAL_HANDLERS, "1")
	_ = sdl.SDL_SetHint(sdl.SDL_HINT_QUIT_ON_LAST_WINDOW_CLOSE, "0")
	if err := sdl.SDL_Init(sdl.SDL_INIT_VIDEO); err != nil {
		return nil, err
	}
	p := &Player{volume: o.volume, subs: newSubtitles(), subsFn: o.subtitles, silent: sdl.SDL_Init(sdl.SDL_INIT_AUDIO)}
	var err error
	if p.event, err = sdl.SDL_RegisterEvents(1); err == nil {
		p.screen, err = newScreen(o.title)
	}
	if err != nil {
		sdl.SDL_Quit()
		return nil, err
	}
	if o.fullscreen {
		p.SetFullscreen(true)
	}
	open = p
	return p, nil
}

// Close closes the window. It's called from the function main.
func (p *Player) Close() error {
	if err := onMain(); err != nil {
		return err
	}
	openMu.Lock()
	defer openMu.Unlock()
	if open != p {
		return nil
	} else if p.current() != nil {
		return gomedia.ErrBadParameter.With("the player is playing")
	}
	p.screen.Close()
	sdl.SDL_Quit()
	open = nil
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - PLAYING

// Run calls a function in another goroutine, and plays the frames which that gives to
// Frame, such as a graph's Run:
//
//	graph.AddFrameTarget("player", p.Frame)
//	err := p.Run(ctx, graph.Run)
//
// It returns once they've been played, or straight away when the function returns an
// error, which it also returns. When the window is closed, the function's context is
// cancelled, and Run waits for it to return, and isn't an error. It's called from the
// function main.
func (p *Player) Run(ctx context.Context, fn func(context.Context) error) error {
	if fn == nil {
		return gomedia.ErrBadParameter.With("the function is nil")
	}
	return p.play(ctx, &run{video: -1, audio: -1, text: NoSubtitles, bestText: NoSubtitles}, func(ctx context.Context, _ *run) error { return fn(ctx) })
}

// Play plays a reader from where it is, or streams of it, which are otherwise the best
// video and audio. Its subtitles aren't shown at first, unless their stream is given. It
// returns as Run does.
func (p *Player) Play(ctx context.Context, r *reader.Reader, streams ...int) error {
	if r == nil {
		return gomedia.ErrBadParameter.With("the reader is nil")
	}
	u, err := newRun(r, streams)
	if err != nil {
		return err
	}
	return p.play(ctx, u, func(ctx context.Context, u *run) error { return p.decode(ctx, r, u) })
}

// Frame plays a frame, once there's room for it, for a function which Run has called. It's
// a reader.FrameFn, so is given to a graph or decoder. The frames of one video stream and
// one audio stream are played, at their own times, and the subtitles of any stream can be
// shown. The frame can be reused when it returns.
func (p *Player) Frame(f frame.Frame) error {
	u := p.current()
	if u == nil {
		return gomedia.ErrBadParameter.With("frames are only played during Run")
	}
	return u.frame(f)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - CONTROLS

// Pause pauses, or goes on. It can be paused before it plays.
func (p *Player) Pause(paused bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paused = paused
	if p.run != nil {
		p.run.pause(paused, time.Now())
	}
	p.do(func() {
		// The display can go to sleep when it's paused
		if paused {
			_ = sdl.SDL_EnableScreenSaver()
		} else {
			_ = sdl.SDL_DisableScreenSaver()
		}
	})
}

// Paused returns whether it's paused
func (p *Player) Paused() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}

// Position returns the position which is playing, or was last. For a reader it's from the
// start of the media, and otherwise it's the time of the frames.
func (p *Player) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run != nil {
		return p.run.pos(time.Now())
	}
	return p.position
}

// Seek goes to a position, from the start of the media. It's an error when a reader isn't
// playing, or it can't seek, such as when it's live. Going past the end stops.
func (p *Player) Seek(d time.Duration) error {
	u := p.current()
	if u == nil || !u.seekable {
		return gomedia.ErrNotImplemented.With("what's playing can't seek")
	}
	u.seek(max(0, d))
	return nil
}

// SetVolume sets the volume, where 0 is silent, and 1 is the volume of the media
func (p *Player) SetVolume(volume float64) error {
	if err := checkVolume(volume); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.volume = volume
	if p.run != nil {
		return p.run.speaker.setVolume(float32(volume))
	}
	return nil
}

// Volume returns the volume
func (p *Player) Volume() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.volume
}

// SetSubtitles shows the subtitles of a stream of what's playing, or which LoadSubtitles
// returned, or hides them when it's NoSubtitles
func (p *Player) SetSubtitles(stream int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.wake()
	return p.subs.choose(stream)
}

// Subtitles returns the stream whose subtitles are shown, or what LoadSubtitles returned,
// or NoSubtitles
func (p *Player) Subtitles() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.subs.chosen()
}

// LoadSubtitles reads all the subtitles of another reader, such as of an SRT file, and
// shows them over what's playing, or is played next. Their times are from the start of its
// video or sound, when it has any, and otherwise from zero. It returns what SetSubtitles shows them again by. The reader can then be closed.
func (p *Player) LoadSubtitles(ctx context.Context, r *reader.Reader) (int, error) {
	if r == nil {
		return NoSubtitles, gomedia.ErrBadParameter.With("the reader is nil")
	}
	stream, exists := r.BestStream(profile.Subtitle)
	if !exists {
		return NoSubtitles, gomedia.ErrNotFound.With("there are no subtitles")
	}
	var start time.Duration
	first := true
	for i, prof := range r.Streams() {
		if kind := prof.Type(); (kind == profile.Video || kind == profile.Audio) && r.HasStartTime(i) {
			if at := r.StartTime(i); first || at < start {
				start, first = at, false
			}
		}
	}

	// They're added once they've all been read, to what's playing by then
	from := newSubtitles()
	from.play([]int{stream}, NoSubtitles, NoSubtitles, fontsOf(r))
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		if f, ok := f.(*frame.SubtitleFrame); ok {
			return from.add(f, start, 0)
		}
		return nil
	})
	if err != nil {
		return NoSubtitles, err
	} else if err := decoder.Add(stream); err != nil {
		return NoSubtitles, err
	} else if err := r.Decode(ctx, nil, decoder); err != nil {
		return NoSubtitles, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.wake()
	return p.subs.load(from, stream), nil
}

// SetFullscreen makes the window fill the display, or goes back, when the system allows
// it. It can be set before it plays.
func (p *Player) SetFullscreen(fullscreen bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.do(func() { _ = sdl.SDL_SetWindowFullscreen(p.screen.window, fullscreen) })
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func onMain() error {
	if sdl.SDL_GetCurrentThreadID() != mainThread {
		return gomedia.ErrBadParameter.With("the player is only used from the function main")
	}
	return nil
}

func checkVolume(volume float64) error {
	if !(volume >= 0 && volume <= 1) {
		return gomedia.ErrBadParameter.Withf("the volume %v isn't from 0 to 1", volume)
	}
	return nil
}

func (p *Player) current() *run {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.run
}

// do has the main thread call a function. The lock is held.
func (p *Player) do(fn func()) {
	p.todo = append(p.todo, fn)
	p.wake()
}

// wake has the main thread look again. It's only that it does so later when it fails, such
// as when there are a great many events.
func (p *Player) wake() {
	_ = sdl.SDL_PushEvent(p.event, 0)
}

// play plays what a function adds
func (p *Player) play(ctx context.Context, u *run, fn func(context.Context, *run) error) error {
	if err := onMain(); err != nil {
		return err
	} else if err := ctx.Err(); err != nil {
		return err
	}
	inner, cancel := context.WithCancel(ctx)
	defer cancel()

	// Start
	p.mu.Lock()
	if p.run != nil || open != p {
		p.mu.Unlock()
		return gomedia.ErrBadParameter.With("the player is playing, or closed")
	}
	timeline := newTimeline(p.wake, p.paused)
	if u.timeline = timeline; u.known() {
		u.want(u.video >= 0, u.audio >= 0)
	}
	u.ctx, u.converter.p010, u.speaker.volume, u.silent = inner, p.screen.p010, float32(p.volume), p.silent
	p.run, u.subs = u, p.subs
	u.subs.play(u.texts, u.text, u.bestText, u.fonts)
	p.mu.Unlock()
	p.screen.clear()

	// What's waiting for room lets go when it's cancelled
	defer context.AfterFunc(inner, func() {
		u.stop()
		p.wake()
	})()

	var wg sync.WaitGroup
	added, fed := make(chan error, 1), make(chan error, 1)
	wg.Go(func() {
		added <- fn(inner, u)
		u.end()
	})
	wg.Go(func() { fed <- u.feedSpeaker(inner) })
	err := p.loop(inner, u, added, fed)

	// Stop
	cancel()
	u.stop()
	p.mu.Lock()
	p.position = u.pos(time.Now())
	p.mu.Unlock()
	wg.Wait()
	p.mu.Lock()
	p.run, p.subs = nil, newSubtitles()
	p.mu.Unlock()
	u.speaker.Close()
	u.converter.Close()
	if err == nil {
		err = ctx.Err()
	}
	return err
}

// loop shows pictures and handles events, until everything's played, it's cancelled, or
// the window is closed
func (p *Player) loop(ctx context.Context, u *run, added, fed <-chan error) error {
	redraw := p.screen.shown // Without the last picture
	for {
		// Events
		for {
			event, ok := sdl.SDL_PollEvent()
			if !ok {
				break
			}
			if stop, draw := p.handle(u, event); stop {
				return nil
			} else if draw {
				redraw = true
			}
		}
		p.mu.Lock()
		todo := p.todo
		p.todo = nil
		p.mu.Unlock()
		for _, fn := range todo {
			fn()
		}
		select {
		case err := <-added:
			if err != nil {
				return err
			}
		case err := <-fed:
			if err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		default:
		}

		// Pictures
		pic, wait, finished := u.next(time.Now())
		if pic != nil {
			err := p.screen.set(pic.image)
			pic.image.Close()
			if err != nil {
				return err
			}
			redraw = true
		} else if u.soundOnly() && !p.screen.shown {
			if err := p.screen.show(defaultWidth, defaultHeight); err != nil {
				return err
			}
			redraw = true
		}
		if p.screen.shown {
			// They can change between pictures
			if changed, err := p.screen.subtitle(u.subs, u.pos(time.Now())); err != nil {
				return err
			} else if changed {
				redraw = true
			}
			if u.subs.chosen() != NoSubtitles && !p.Paused() {
				wait = min(wait, subtitleInterval)
			}
		}
		if redraw {
			if err := p.screen.draw(); err != nil {
				return err
			}
			redraw = false
			continue // Drawing may have waited for the display
		}
		if finished {
			// The error is there before the end is
			select {
			case err := <-added:
				return err
			default:
				return nil
			}
		}

		// Wait for an event, which is left for the top of the loop
		if event, ok := sdl.SDL_WaitEventTimeout(wait); ok {
			if stop, draw := p.handle(u, event); stop {
				return nil
			} else if draw {
				redraw = true
			}
		}
	}
}

// handle handles an event, and returns whether to stop, and whether to draw again
func (p *Player) handle(u *run, event *sdl.SDL_Event) (stop, draw bool) {
	switch event.Type() {
	case sdl.SDL_EVENT_QUIT, sdl.SDL_EVENT_WINDOW_CLOSE_REQUESTED:
		return true, false
	case sdl.SDL_EVENT_WINDOW_EXPOSED, sdl.SDL_EVENT_WINDOW_PIXEL_SIZE_CHANGED:
		return false, true
	case sdl.SDL_EVENT_WINDOW_ENTER_FULLSCREEN:
		_ = sdl.SDL_HideCursor()
		return false, true
	case sdl.SDL_EVENT_WINDOW_LEAVE_FULLSCREEN:
		_ = sdl.SDL_ShowCursor()
		return false, true
	case sdl.SDL_EVENT_MOUSE_BUTTON_DOWN:
		if button, clicks := event.Button(); button == 1 && clicks == 2 {
			p.SetFullscreen(!p.screen.fullscreen())
		}
	case sdl.SDL_EVENT_MOUSE_WHEEL:
		_, y := event.Wheel()
		p.louder(float64(y) * volumeStep / 2)
	case sdl.SDL_EVENT_KEY_DOWN:
		key, mod, repeat := event.Key()
		if mod&(sdl.SDL_KMOD_CTRL|sdl.SDL_KMOD_ALT|sdl.SDL_KMOD_GUI) != 0 {
			return false, false
		}
		switch key {
		case sdl.SDLK_LEFT:
			p.skip(u, -seekStep)
		case sdl.SDLK_RIGHT:
			p.skip(u, seekStep)
		case sdl.SDLK_UP:
			p.louder(volumeStep)
		case sdl.SDLK_DOWN:
			p.louder(-volumeStep)
		}
		if repeat {
			return false, false
		}
		switch key {
		case sdl.SDLK_SPACE:
			p.Pause(!p.Paused())
		case 's':
			p.subtitleKey(mod&sdl.SDL_KMOD_SHIFT != 0)
		case 'f':
			p.SetFullscreen(!p.screen.fullscreen())
		case sdl.SDLK_ESCAPE:
			p.SetFullscreen(false)
		case 'q':
			return true, false
		}
	}
	return false, false
}

// subtitleKey shows the subtitles or hides them, or shows the next ones
func (p *Player) subtitleKey(next bool) {
	p.mu.Lock()
	subs := p.subs
	p.mu.Unlock()
	if next {
		subs.cycle()
	} else {
		subs.toggle()
	}
	if p.subsFn != nil {
		p.subsFn(subs.chosen())
	}
}

// skip goes forward or back, but not past the end
func (p *Player) skip(u *run, d time.Duration) {
	if u.seekable {
		u.seek(max(0, min(p.Position()+d, u.duration)))
	}
}

func (p *Player) louder(d float64) {
	_ = p.SetVolume(max(0, min(1, p.Volume()+d)))
}

// newRun returns what's needed to play streams of a reader
func newRun(r *reader.Reader, streams []int) (*run, error) {
	u := &run{video: -1, audio: -1, text: NoSubtitles, bestText: NoSubtitles, duration: r.Duration()}
	all := r.Streams()
	if len(all) == 0 {
		return nil, gomedia.ErrNotFound.With("the media has no streams, such as when a live stream isn't being sent")
	}
	if len(streams) == 0 {
		if v, ok := r.BestStream(profile.Video); ok && r.CheckDecoder(v) == nil {
			streams = append(streams, v)
		}
		if a, ok := r.BestStream(profile.Audio, streams...); ok && r.CheckDecoder(a) == nil {
			streams = append(streams, a)
		}
		if len(streams) == 0 {
			return nil, gomedia.ErrNotFound.With("there's no video or audio which can be played")
		}
	}
	for _, stream := range streams {
		prof, exists := all[stream]
		if !exists {
			return nil, gomedia.ErrNotFound.Withf("stream %d", stream)
		} else if err := r.CheckDecoder(stream); err != nil {
			return nil, err
		}
		field := &u.video
		switch prof.Type() {
		case profile.Video:
		case profile.Audio:
			field = &u.audio
		case profile.Subtitle:
			field = &u.text
		default:
			return nil, gomedia.ErrBadParameter.Withf("stream %d isn't video, audio or subtitles", stream)
		}
		if *field >= 0 {
			return nil, gomedia.ErrBadParameter.Withf("streams %d and %d have the same type", *field, stream)
		}
		*field = stream
	}
	if !u.known() {
		return nil, gomedia.ErrBadParameter.With("subtitles are only played with video or audio")
	}
	for i, stream := range u.playing() {
		if start := r.StartTime(stream); i == 0 || start < u.start {
			u.start = start
		}
	}

	// All the subtitles are decoded, so that they're there when they're shown
	for i, prof := range all {
		if prof.Type() == profile.Subtitle && r.CheckDecoder(i) == nil {
			u.texts = append(u.texts, i)
		}
	}
	if len(u.texts) > 0 {
		// Those which are forced may only be for what's said in another language
		full := slices.DeleteFunc(slices.Clone(u.texts), func(i int) bool {
			s, ok := all[i].(*profile.StreamProfile)
			return ok && s.Disposition().Is(ff.AV_DISPOSITION_FORCED)
		})
		if len(full) == 0 {
			full = u.texts
		}
		u.bestText, _ = r.BestStreamOf(profile.Subtitle, full, u.playing()...)
		u.fonts = fontsOf(r)
	}
	u.seekable = u.duration > 0 && !r.IsDevice()
	return u, nil
}

// decode adds a reader's frames, and seeks when that's asked for. It returns when it's
// cancelled, as there may be a seek once everything's been added.
func (p *Player) decode(ctx context.Context, r *reader.Reader, u *run) error {
	if u.video >= 0 {
		if err := r.LookAhead(ctx, u.video); err != nil {
			return err
		}
		u.mirrored, u.angle = r.Mirrored(u.video), r.Rotation(u.video)
	}

	// Stop reading for a seek, which is taken below
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		if err := u.frame(f); err != nil {
			return err
		} else if u.seeking() {
			return io.EOF
		}
		return nil
	})
	if err != nil {
		return err
	}
	stream := u.audio
	if u.video >= 0 {
		stream = u.video
	}
	streams := r.Streams()
	for _, s := range append(u.playing(), u.texts...) {
		var opts []string
		if streams[s].Par().CodecID() == ff.AV_CODEC_ID_EIA_608 {
			// Otherwise a closed caption is only read when it ends
			opts = append(opts, "real_time=1")
		}
		if err := decoder.Add(s, opts...); err != nil {
			return err
		}
	}
	for {
		// Without a function for packets, a reader can skip the other streams
		if err := r.Decode(ctx, nil, decoder); err != nil {
			return err
		}
		u.end()
		d, ok := u.waitSeek()
		if !ok {
			return nil
		}
		// Seeking by the video goes to its first picture, which may be after some sound
		at, by := d+u.start, stream
		if u.audio >= 0 && at < r.StartTime(stream) {
			by = u.audio
		}
		err := r.Seek(ctx, by, at)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			u.subs.sought(max(u.pictureEnd, u.soundEnd))
			u.pictureEnd, u.soundEnd = d, d
		}
		// It goes on from where it was when it can't
		u.sought(d, err == nil)
	}
}

// fontsOf returns the fonts which are in a reader, for its subtitles
func fontsOf(r *reader.Reader) (fonts [][]byte) {
	for _, attachment := range r.Attachments() {
		if attachment.IsFont() {
			fonts = append(fonts, attachment.Data)
		}
	}
	return fonts
}

// playing returns the video and audio streams which are chosen
func (u *run) playing() (streams []int) {
	for _, stream := range []int{u.video, u.audio} {
		if stream >= 0 {
			streams = append(streams, stream)
		}
	}
	return streams
}

// known returns whether the streams are chosen
func (u *run) known() bool {
	return u.video >= 0 || u.audio >= 0
}

// frame adds a frame
func (u *run) frame(f frame.Frame) error {
	u.add.Lock()
	defer u.add.Unlock()
	if err := u.ctx.Err(); err != nil {
		return err
	}
	switch f := f.(type) {
	case *frame.VideoFrame:
		if err := u.choose(&u.video, f.Stream()); err != nil {
			return err
		}
		return u.picture(f)
	case *frame.AudioFrame:
		if err := u.choose(&u.audio, f.Stream()); err != nil {
			return err
		}
		return u.sound(f)
	case *frame.SubtitleFrame:
		return u.subs.add(f, u.start, u.pos(time.Now()))
	default:
		return gomedia.ErrNotImplemented.Withf("%T isn't video, audio or subtitles", f)
	}
}

// choose sets the stream to the first which there's a frame of
func (u *run) choose(field *int, stream int) error {
	if *field < 0 {
		*field = stream
	} else if *field != stream {
		return gomedia.ErrBadParameter.Withf("frames are from streams %d and %d, and one of each type is played", *field, stream)
	}
	return nil
}

func (u *run) picture(f *frame.VideoFrame) error {
	at, ok := f.Time()
	if at -= u.start; !ok {
		at = u.pictureEnd
	}
	var d time.Duration
	if tb := f.TimeBase(); f.Duration() > 0 && tb.Num() > 0 && tb.Den() > 0 {
		d = time.Duration(float64(f.Duration()) * float64(tb.Num()) / float64(tb.Den()) * float64(time.Second))
	}
	u.pictureEnd = at + d
	image, err := u.converter.surface(f)
	if err != nil {
		return err
	}
	image.mirrored, image.angle = u.mirrored, u.angle
	size := 0
	for _, plane := range image.planes {
		size += len(plane)
	}
	u.addPicture(&picture{time: at, duration: d, size: size, image: image}, time.Now)
	return u.ctx.Err()
}

func (u *run) sound(f *frame.AudioFrame) error {
	if u.silent != nil {
		return u.silent
	} else if err := u.speaker.open(f.SampleRate()); err != nil {
		return err
	}
	at, ok := f.Time()
	if at -= u.start; !ok {
		at = u.soundEnd
	}
	data, d, err := u.speaker.convert(f)
	if err != nil {
		return err
	}
	u.soundEnd = at + d
	u.addSound(sound{time: at, duration: d, data: data}, u.speaker.Trim, time.Now)
	return u.ctx.Err()
}

// feedSpeaker gives the speakers sound until it's cancelled
func (u *run) feedSpeaker(ctx context.Context) error {
	ticker := time.NewTicker(feedInterval)
	defer ticker.Stop()
	seeks := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		if !u.speaker.ready() {
			continue
		}
		var err error
		if seeks, err = u.feed(&u.speaker, seeks, time.Now()); err != nil {
			// The main thread looks again
			defer u.wake()
			return errors.Join(gomedia.ErrInternalError.With("can't play sound"), err)
		}
	}
}
