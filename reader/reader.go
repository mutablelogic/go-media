package reader

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	fileurl "github.com/mutablelogic/go-media/internal/fileurl"
	interrupt "github.com/mutablelogic/go-media/internal/interrupt"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Reader is a wrapper around an AVFormatContext that provides a higher-level
// interface for reading media files.
type Reader struct {
	sync.Mutex
	opts
	input       *ff.AVFormatContext
	avio        *ff.AVIOContextEx
	io          *io_callback         // Reads the io.Reader, when it's NewReader's, or nil
	begun       bool                 // Whether anything has been read, since the last Seek
	sought      *seekPoint           // Where that went, or nil
	interrupted bool                 // A read was stopped while it waited, so the next needs a seek
	ahead       []*ff.AVPacket       // Read already, for the next reads
	wait        *interrupt.Interrupt // Stops a read which is waiting, or nil when it's NewReader's
	skips       skips                // Streams which haven't been read

	looking  sync.Mutex      // Taken before the reader's own
	pictures map[int]picture // Of the streams whose first picture was looked for
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// retryDelay is how long Decode waits to read again when no data is
// available yet, such as from a capture device
const retryDelay = 5 * time.Millisecond

// maxFrameRate is the least frame rate of a device which isn't taken as one,
// when it's also what the stream's timebase counts
const maxFrameRate = 1000

// interruptDelay is how long a read has to return once it's cancelled, before
// it's stopped, so that a file's isn't, and can be read again
const interruptDelay = 100 * time.Millisecond

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// Open media from a URL, file path or device, as FFmpeg takes it, except that a
// "file://" URL is decoded, so "file:///a%20b.mp4" is "/a b.mp4", and can't have
// a query or fragment. The context's error is returned when it's cancelled first,
// such as while a server doesn't answer. It's only for opening the media: Decode
// has its own.
func Open(ctx context.Context, url string, opt ...Opt) (*Reader, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	self := new(Reader)

	// Set reader options
	if err := self.opts.apply(opt...); err != nil {
		return nil, err
	}

	// Get the options
	dict := ff.AVUtil_dict_alloc()
	defer ff.AVUtil_dict_free(dict)
	if len(self.options) > 0 {
		if err := ff.AVUtil_dict_parse_string(dict, strings.Join(self.options, " "), "=", " ", ff.AV_DICT_NONE); err != nil {
			return nil, err
		}
	}

	// Open the device or stream
	filename, err := fileurl.Parse(url)
	if err != nil {
		return nil, err
	}
	if self.wait = interrupt.New(); self.wait == nil {
		return nil, gomedia.ErrInternalError.With("failed to allocate an interrupt")
	}
	defer self.wait.Watch(ctx, 0)()
	if input, err := ff.AVFormat_open_url_interrupt(filename, self.opts.input, dict, self.wait.Context()); err != nil {
		self.wait.Close()
		return nil, cmp.Or(ctx.Err(), err)
	} else {
		self.input = input
	}

	// Find stream information and do rest of the initialization. It may not be
	// an error when it's cancelled, with only some of it.
	r, err := self.open()
	if cerr := ctx.Err(); cerr != nil {
		if err == nil {
			r.Close()
		}
		err = cerr
	}
	if err != nil {
		self.wait.Close()
		return nil, err
	}
	return r, nil
}

// seekable returns whether a reader can seek. A file which is a pipe, such
// as redirected standard input, is an io.Seeker, whose seeks fail, so a
// seek which doesn't move is tried.
func seekable(r io.Reader) bool {
	seeker, ok := r.(io.Seeker)
	if !ok {
		return false
	}
	_, err := seeker.Seek(0, io.SeekCurrent)
	return err == nil
}

// Create a new reader from an io.Reader
func NewReader(r io.Reader, opt ...Opt) (*Reader, error) {
	self := new(Reader)

	// Set reader options
	if err := self.opts.apply(opt...); err != nil {
		return nil, err
	}

	// Get the options
	dict := ff.AVUtil_dict_alloc()
	defer ff.AVUtil_dict_free(dict)
	if len(self.options) > 0 {
		if err := ff.AVUtil_dict_parse_string(dict, strings.Join(self.options, " "), "=", " ", ff.AV_DICT_NONE); err != nil {
			return nil, err
		}
	}

	// Allocate the AVIO context
	self.io = &io_callback{r: r}
	self.avio = ff.AVFormat_avio_alloc_context(ioBufferSize, false, self.io)
	if self.avio == nil {
		return nil, gomedia.ErrInternalError.Withf("failed to allocate AVIO context")
	}

	// A reader which can't seek says so, or a demuxer which seeks, such as
	// WAV's, loses the start of the stream
	if !seekable(r) {
		self.avio.SetSeekable(false)
	}

	// Open the stream
	if ctx, err := ff.AVFormat_open_reader(self.avio, self.opts.input, dict); err != nil {
		ff.AVFormat_avio_context_free(self.avio)
		return nil, self.io.readErr(err)
	} else {
		self.input = ctx
	}

	// Find stream information and do rest of the initialization
	return self.open()
}

func (r *Reader) open() (*Reader, error) {
	// Find stream information
	if err := ff.AVFormat_find_stream_info(r.input, nil); err != nil {
		// AVFormat_close_input, not AVFormat_free_context: it's the correct
		// counterpart to avformat_open_input/AVFormat_open_url/
		// AVFormat_open_reader, closing the underlying file or protocol that
		// opened internally - AVFormat_free_context only frees the struct,
		// leaking that handle (invisible on POSIX, where a still-open file
		// can be deleted/renamed freely, but not on Windows).
		ff.AVFormat_close_input(r.input)
		r.input = nil
		if r.avio != nil {
			ff.AVFormat_avio_context_free(r.avio)
			r.avio = nil
		}
		return nil, r.io.readErr(err)
	}

	// Return success
	if err := r.moveTags(); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// moveTags makes the tags of an Ogg file, which are those of its streams, the
// file's, as they are for other formats. They're the first audio stream's, or the
// first stream's when there's none, without its language. A tag of another stream
// which is the same is removed, and one which isn't is still the stream's.
func (r *Reader) moveTags() error {
	if format := r.input.Input(); format == nil || format.Name() != "ogg" {
		return nil
	}
	var from *ff.AVStream
	for _, stream := range r.input.Streams() {
		if stream.Disposition().Is(ff.AV_DISPOSITION_ATTACHED_PIC) {
			continue
		}
		audio := stream.CodecPar().CodecType() == ff.AVMEDIA_TYPE_AUDIO
		if audio || from == nil {
			from = stream
		}
		if audio {
			break
		}
	}
	if from == nil {
		return nil
	}

	tags := r.input.Metadata()
	for _, tag := range ff.AVUtil_dict_entries(from.Metadata()) {
		if strings.EqualFold(tag.Key(), "language") {
			continue
		}
		if err := ff.AVUtil_dict_set(tags, tag.Key(), tag.Value(), ff.AV_DICT_NONE); err != nil {
			return err
		}
	}
	r.input.SetMetadata(tags)
	moved := make(map[string]string)
	for _, tag := range ff.AVUtil_dict_entries(tags) {
		moved[tag.Key()] = tag.Value()
	}
	for _, stream := range r.input.Streams() {
		tags := stream.Metadata()
		for key, value := range moved {
			tag := ff.AVUtil_dict_get(tags, key, nil, ff.AV_DICT_NONE)
			if tag == nil || tag.Value() != value {
				continue
			}
			if _, err := ff.AVUtil_dict_delete(tags, key); err != nil {
				return err
			}
		}
		stream.SetMetadata(tags)
	}
	return nil
}

// Close the reader
func (r *Reader) Close() error {
	var result error

	// Mutex lock to ensure thread safety
	r.Lock()
	defer r.Unlock()

	r.dropAhead()

	// Free resources. See the comment in open() on why this is
	// AVFormat_close_input rather than AVFormat_free_context.
	if r.input != nil {
		ff.AVFormat_close_input(r.input)
		r.input = nil
	}
	if r.avio != nil {
		ff.AVFormat_avio_context_free(r.avio)
		r.avio = nil
	}
	if r.wait != nil {
		r.wait.Close()
	}

	// Return any errors
	return result
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// BestStream returns the index of the stream of a type, such as profile.Audio, which
// a player would choose, and whether there is one. It's the one which its file says
// is the default, rather than one for people who can't see or hear well, and then
// the one with the highest bitrate, or the largest picture when that's the same or
// isn't known. One which can't be decoded is only returned when none can.
//
// A file, such as a recording of television, may have several programs. When a
// related stream is given, such as the video to find the audio for, it's the best
// one of that stream's program, if it has one of the type.
func (r *Reader) BestStream(t profile.CodecType, related ...int) (int, bool) {
	return r.BestStreamOf(t, slices.Collect(maps.Keys(r.Streams())), related...)
}

// BestStreamOf returns the best stream of a type, as BestStream does, of those whose
// indexes are given
func (r *Reader) BestStreamOf(t profile.CodecType, streams []int, related ...int) (int, bool) {
	// Artwork isn't one of the streams
	all := r.Streams()
	candidates := make([]int, 0, len(streams))
	for _, index := range streams {
		if stream, exists := all[index]; exists && stream.Type() == t {
			candidates = append(candidates, index)
		}
	}
	if len(candidates) == 0 {
		return 0, false
	}
	return slices.MaxFunc(r.related(candidates, related), func(a, b int) int {
		x, y := rankOf(r.input.Stream(a)), rankOf(r.input.Stream(b))
		return cmp.Or(
			cmp.Compare(x.decodes, y.decodes), cmp.Compare(x.disposition, y.disposition),
			cmp.Compare(x.bitrate, y.bitrate), cmp.Compare(x.pixels, y.pixels), cmp.Compare(b, a),
		)
	}), true
}

// FirstStream returns the index of the first stream of a type, such as
// profile.Video, and whether there is one. See BestStream for the one to use.
func (r *Reader) FirstStream(t profile.CodecType) (int, bool) {
	first, exists := 0, false
	for index, stream := range r.Streams() {
		if stream.Type() == t && (!exists || index < first) {
			first, exists = index, true
		}
	}
	return first, exists
}

// PacketTime returns when a packet which Decode reads is decoded, or presented if
// that isn't known, and whether either is. It's in its stream's own timestamps,
// which may not start at zero.
func (r *Reader) PacketTime(packet *Packet) (time.Duration, bool) {
	if r.input == nil || packet == nil {
		return 0, false
	}
	stream, ts := r.input.Stream(packet.StreamIndex()), packet.Dts()
	if ts == int64(ff.AV_NOPTS_VALUE) {
		ts = packet.Pts()
	}
	if stream == nil || ts == int64(ff.AV_NOPTS_VALUE) {
		return 0, false
	}
	return time.Duration(ff.AVUtil_rational_rescale_q(ts, stream.TimeBase(), ff.AVUtil_rational(1, int(time.Second)))), true
}

// Return the duration of the media stream, returns zero if unknown
func (r *Reader) Duration() time.Duration {
	if r.input == nil {
		return 0
	}
	duration := r.input.Duration()
	if duration > 0 {
		// Divide before multiplying: duration is in AV_TIME_BASE (µs) units,
		// and multiplying by time.Second first overflows int64 for anything
		// longer than ~2.56 hours. time.Second/AV_TIME_BASE is exact (1e9/1e6
		// = 1000), so reordering loses no precision.
		return time.Duration(duration) * (time.Second / time.Duration(ff.AV_TIME_BASE))
	}
	return 0
}

// StartTime returns the time of the first frame of a stream, in the
// stream's own timestamps, which isn't zero for some formats, such as
// MPEG-TS. It's zero if it's unknown, or the stream isn't found.
func (r *Reader) StartTime(stream int) time.Duration {
	if r.input == nil {
		return 0
	}
	ctx := r.input.Stream(stream)
	if ctx == nil || ctx.StartTime() == int64(ff.AV_NOPTS_VALUE) {
		return 0
	}
	return time.Duration(ff.AVUtil_rational_rescale_q(ctx.StartTime(), ctx.TimeBase(), ff.AVUtil_rational(1, int(time.Second))))
}

// HasStartTime returns whether the time of the first frame of a stream is
// known
func (r *Reader) HasStartTime(stream int) bool {
	if r.input == nil {
		return false
	}
	ctx := r.input.Stream(stream)
	return ctx != nil && ctx.StartTime() != int64(ff.AV_NOPTS_VALUE)
}

// SampleAspectRatio returns the sample aspect ratio of a video stream, the
// width of a pixel divided by its height: the container's if it gives one,
// such as from Matroska's display size, or the codec's, as
// av_guess_sample_aspect_ratio does without a frame. It's 0:1 if neither
// gives one, or the stream isn't found.
func (r *Reader) SampleAspectRatio(stream int) ff.AVRational {
	if r.input == nil {
		return ff.AVUtil_rational(0, 1)
	}
	ctx := r.input.Stream(stream)
	if ctx == nil {
		return ff.AVUtil_rational(0, 1)
	}
	if sar := ctx.SampleAspectRatio(); sar.Num() > 0 && sar.Den() > 0 {
		return sar
	}
	if sar := ctx.CodecPar().SampleAspectRatio(); sar.Num() > 0 && sar.Den() > 0 {
		return sar
	}
	return ff.AVUtil_rational(0, 1)
}

// FrameRate returns the frame rate of a video stream, from the container and
// codec, as av_guess_frame_rate does, or the rate which a device was opened
// with. It's 0:1 if none of them gives one, or the stream isn't found.
func (r *Reader) FrameRate(stream int) ff.AVRational {
	if r.input == nil {
		return ff.AVUtil_rational(0, 1)
	}
	ctx := r.input.Stream(stream)
	if ctx == nil {
		return ff.AVUtil_rational(0, 1)
	}
	guess := ff.AVFormat_guess_frame_rate(r.input, ctx)
	if r.IsDevice() {
		asked := ff.AVUtil_rational(0, 1)
		if value, err := ff.AVUtil_opt_get(unsafe.Pointer(r.input), "framerate", ff.AV_OPT_SEARCH_CHILDREN); err == nil && value != "" {
			if rate, err := ff.AVUtil_parse_video_rate(value); err == nil {
				asked = rate
			}
		}
		guess = deviceFrameRate(guess, ctx.TimeBase(), asked)
	}
	if known(guess) {
		return guess
	}
	return ff.AVUtil_rational(0, 1)
}

// known returns true if a frame rate or timebase is set
func known(r ff.AVRational) bool {
	return r.Num() > 0 && r.Den() > 0
}

// deviceFrameRate returns the rate which FFmpeg guessed for a device's stream,
// or the one which was asked for, when it's close to it, as the guess is from a
// few frames, or there's no guess. FFmpeg's is the stream's timebase when it
// hasn't read enough frames, as a camera's are large. It's 0:1 when there's
// neither.
func deviceFrameRate(guess, timebase, asked ff.AVRational) ff.AVRational {
	rate := 0.0
	if known(guess) {
		rate = ff.AVUtil_rational_q2d(guess)
		if known(timebase) && rate >= maxFrameRate && math.Abs(rate*ff.AVUtil_rational_q2d(timebase)-1) < 1e-6 {
			rate = 0
		}
	}
	if known(asked) && math.Abs(ff.AVUtil_rational_q2d(asked)-rate) <= rate*0.05 || rate == 0 {
		guess = asked
	}
	if known(guess) {
		return guess
	}
	return ff.AVUtil_rational(0, 1)
}

// Seek to a specific time in the media stream, in the stream's own
// timestamps (see StartTime).
//
// The context's error is returned when it's cancelled first, as some formats read to find
// the time, such as from a network, and the reader then needs another Seek. As for Decode,
// one from NewReader waits for its io.Reader.
func (r *Reader) Seek(ctx context.Context, stream int, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	} else if r.input == nil {
		return gomedia.ErrInternalError.With("reader is closed")
	}
	s := r.input.Stream(stream)
	if s == nil {
		return gomedia.ErrBadParameter.With("stream not found")
	}
	// Rescale from nanoseconds (time.Duration's unit) to the stream's own
	// timebase using exact integer arithmetic, rather than a float64
	// division which would lose precision for large durations.
	tb := ff.AVUtil_rational_rescale_q(int64(d), ff.AVUtil_rational(1, int(time.Second)), s.TimeBase())
	// At the moment, it seeks to the previous keyframe
	r.dropAhead()
	if r.interrupted {
		r.input.ClearError()
	}
	defer r.watch(ctx)()
	err := ff.AVFormat_seek_frame(r.input, s.Index(), tb, ff.AVSEEK_FLAG_BACKWARD)
	if r.wait != nil && r.wait.IsSet() {
		// It may have stopped anywhere, or say that it found the time
		r.begun, r.interrupted = true, true
		return ctx.Err()
	} else if err != nil {
		r.begun = true
		return r.io.readErr(err)
	}
	r.interrupted, r.begun, r.sought = false, false, &seekPoint{s.Index(), tb}
	r.skips = skips{}

	// Look again for what wasn't found
	r.looking.Lock()
	defer r.looking.Unlock()
	maps.DeleteFunc(r.pictures, func(_ int, p picture) bool { return !p.found })
	return nil
}

// Return the metadata for the media stream, filtering by the specified keys
// if there are any. Artwork and chapters are excluded even when keys is
// empty ("no filter") - artwork because it's binary content rather than a
// descriptive tag, and chapters because each is a structured start/end/tags
// value rather than a flat string one, so a caller has to ask for the
// "artwork"/"chapter" key by name to get either back.
func (r *Reader) Metadata(keys ...string) []gomedia.Metadata {
	if r.input == nil {
		return nil
	}

	entries := ff.AVUtil_dict_entries(r.input.Metadata())
	result := make([]gomedia.Metadata, 0, len(entries))
	for _, entry := range entries {
		// Artwork is handled separately below, from attached-pic streams
		if entry.Key() == gomedia.MetaArtwork {
			continue
		}
		if len(keys) == 0 || slices.Contains(keys, entry.Key()) {
			result = append(result, gomedia.NewMetadata(entry.Key(), entry.Value()))
		}
	}

	// Obtain any artwork from the streams, only if explicitly requested
	if slices.Contains(keys, gomedia.MetaArtwork) {
		for _, stream := range r.input.Streams() {
			if packet := stream.AttachedPic(); packet != nil {
				result = append(result, gomedia.NewMetadata(gomedia.MetaArtwork, packet.Bytes()))
			}
		}
	}

	// Obtain chapter markers, only if explicitly requested - these live in
	// their own array on the container (AVFormatContext.chapters), not in
	// its metadata dict, so they need fetching separately either way.
	if slices.Contains(keys, gomedia.MetaChapter) {
		for _, chapter := range r.input.Chapters() {
			tb := chapter.TimeBase()

			entries := ff.AVUtil_dict_entries(chapter.Metadata())
			tags := make(map[string]string, len(entries))
			for _, entry := range entries {
				tags[entry.Key()] = entry.Value()
			}

			result = append(result, gomedia.NewMetadata(gomedia.MetaChapter, gomedia.Chapter{
				Start:    time.Duration(ff.AVUtil_rational_rescale_q(chapter.Start(), tb, ff.AVUtil_rational(1, int(time.Second)))),
				End:      time.Duration(ff.AVUtil_rational_rescale_q(chapter.End(), tb, ff.AVUtil_rational(1, int(time.Second)))),
				Metadata: tags,
			}))
		}
	}

	// Return all the metadata
	return result
}

// Return the detected input format for the media stream, or nil if unknown
func (r *Reader) Format() *profile.Format {
	if r.input == nil {
		return nil
	}
	return profile.NewInputFormat(r.input.Input())
}

// IsDevice returns true if the media is from a device which captures it, such as
// a camera or microphone. FFmpeg's "lavfi" device, which makes it with filters,
// isn't one.
func (r *Reader) IsDevice() bool {
	if r.input == nil {
		return false
	}
	format := r.input.Input()
	return format != nil && format.IsDevice() && format.Name() != "lavfi"
}

// Return every stream in the media file as profiles, keyed by their real
// stream index — mirroring the shape writer.WithProfile expects, so a
// caller can remux the whole container directly without dropping any
// stream:
//
//	for i, p := range r.Streams() {
//	    opts = append(opts, writer.WithProfile(i, p))
//	}
//
// Attached-pic (cover art) streams are omitted; artwork is available via
// Metadata's "artwork" key instead.
func (r *Reader) Streams() map[int]profile.Profile {
	if r.input == nil {
		return nil
	}

	result := make(map[int]profile.Profile)
	for _, stream := range r.input.Streams() {
		sp, err := profile.NewStreamProfile(stream)
		if err != nil {
			continue
		}
		result[sp.Index()] = sp
	}
	return result
}

// CheckDecoder returns an error when a stream's frames can't be decoded, as
// there's no decoder for its codec, or it doesn't accept the codec's
// parameters. It opens the decoder, without reading any packets. It's also an
// error while Decode is reading, rather than waiting for it to end.
func (r *Reader) CheckDecoder(stream int) error {
	if !r.TryLock() {
		return gomedia.ErrBadParameter.With("the reader is being read")
	}
	defer r.Unlock()
	if r.input == nil {
		return gomedia.ErrInternalError.With("reader is closed")
	} else if r.input.Stream(stream) == nil {
		return gomedia.ErrNotFound.Withf("stream %d", stream)
	}
	decoder, err := NewDecoder(func(frame.Frame) error { return nil })
	if err != nil {
		return err
	} else if err := decoder.Add(stream); err != nil {
		return err
	}
	return errors.Join(decoder.open(r.input), decoder.close())
}

// Decode packets from the media stream, calling packetfn for every packet
// read from any stream - use this for stream copying or remuxing without
// transcoding. If decoder is non-nil, packets from streams registered with
// decoder.Add are also decoded into frames and passed to the Decoder's
// FrameFn; streams not registered with the Decoder are left as packets only.
// packetfn and decoder may not both be nil.
//
// The other streams of an HLS playlist, such as its other qualities, aren't downloaded
// when packetfn is nil, except for WithContinuous, which compares them. A later call can
// decode them, from where the reader is, but it's an error when the input can't go back,
// such as some live streams.
//
// The reading can be interrupted by cancelling the context, or by either
// callback returning an error or io.EOF. The latter will end the reading
// process early but will not return an error.
//
// Cancelling stops a read which is waiting, such as for a network, except for
// one from NewReader, which waits for its io.Reader, or from a device which
// doesn't check. What had arrived of a packet is lost, and some formats can't go on
// from there, so it's then an error to read again before a Seek. When no read was
// waiting, such as for a file, it goes on from the next packet.
func (r *Reader) Decode(ctx context.Context, packetfn PacketFn, decoder *Decoder) error {
	if packetfn == nil && decoder == nil {
		return gomedia.ErrBadParameter.With("packetfn and decoder cannot both be nil")
	}

	// Lock decoding
	r.Lock()
	defer r.Unlock()

	if r.input == nil {
		return gomedia.ErrInternalError.With("reader is closed")
	} else if r.interrupted {
		return gomedia.ErrBadParameter.With("a read was cancelled while it waited, so the reader can't go on without a Seek")
	}

	// Open the decoder's registered streams for the duration of this call
	if decoder != nil {
		if err := decoder.open(r.input); err != nil {
			return errors.Join(err, decoder.close())
		}
		defer decoder.close()
	}

	// Leave out the streams which nothing is called for
	unskip, err := r.skip(ctx, func(stream int) bool {
		return packetfn != nil || decoder.codecs[stream] != nil
	})
	if err != nil {
		return err
	}
	defer unskip()

	// Allocate packet for reading - this will be reused for each read
	packet := ff.AVCodec_packet_alloc()
	if packet == nil {
		return gomedia.ErrInternalError.With("failed to allocate packet")
	}
	defer ff.AVCodec_packet_free(packet)

	// Stop a read which is waiting when it's cancelled
	defer r.watch(ctx)()

	// Read packets until EOF, context cancellation or error
	var continuity continuity
	for {
		// Unref any previous packet data before reading
		ff.AVCodec_packet_unref(packet)

		// Read next packet from any stream
		if err := r.read(ctx, packet); errors.Is(err, io.EOF) {
			// End of stream - fall through to flush the decoder, if any
			break
		} else if err != nil {
			return err
		}

		if r.continuous {
			continuity.move(r, packet)
		}
		if packetfn != nil {
			if err := packetfn(packet); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
		}

		if decoder != nil {
			if err := decoder.decode(ctx, packet.StreamIndex(), packet); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
		}
	}

	// End of stream: drain any frames buffered by the decoder, which can
	// also be stopped early
	if decoder != nil {
		if err := decoder.flush(ctx); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// watch stops a read which is waiting when a context is cancelled, until the
// function it returns is called
func (r *Reader) watch(ctx context.Context) func() {
	if r.wait == nil {
		return func() {}
	}
	return r.wait.Watch(ctx, interruptDelay)
}

// read reads the next packet of any stream, and returns io.EOF at the end, or the
// context's error when it's cancelled
func (r *Reader) read(ctx context.Context, packet *ff.AVPacket) error {
	r.begun = true
	if len(r.ahead) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		} else if err := ff.AVCodec_packet_ref(packet, r.ahead[0]); err != nil {
			return err
		}
		ff.AVCodec_packet_free(r.ahead[0])
		r.ahead = r.ahead[1:]
	} else if err := r.readInput(ctx, packet); err != nil {
		return err
	}
	r.note(packet)
	return nil
}

// readInput reads the next packet from the input, for read
func (r *Reader) readInput(ctx context.Context, packet *ff.AVPacket) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		r.begin()
		err := ff.AVFormat_read_frame(r.input, packet)
		if r.wait != nil && r.wait.IsSet() {
			// It may be taken as the end, or the packet may only be a part
			r.interrupted = true
			return ctx.Err()
		} else if err == nil && r.again(packet) {
			ff.AVCodec_packet_unref(packet)
			continue
		} else if err == nil {
			return nil
		}
		// A reader's error ends the stream, but isn't its end
		if rerr := r.io.Err(); rerr != nil {
			return rerr
		}
		if !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		// No data available right now, such as from a device which is still
		// capturing - wait a little before retrying, rather than spinning
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryDelay):
		}
	}
}
