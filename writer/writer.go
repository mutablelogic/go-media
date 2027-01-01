package writer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	// Image imports for decoding
	_ "image/gif"  // Register GIF decoder for artwork.DecodeConfig
	_ "image/jpeg" // Register JPEG decoder for artwork.DecodeConfig
	_ "image/png"  // Register PNG decoder for artwork.DecodeConfig

	_ "golang.org/x/image/bmp"  // Register BMP decoder for artwork.DecodeConfig
	_ "golang.org/x/image/webp" // Register WebP decoder for artwork.DecodeConfig

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	fileurl "github.com/mutablelogic/go-media/internal/fileurl"
	interrupt "github.com/mutablelogic/go-media/internal/interrupt"
	types "github.com/mutablelogic/go-media/internal/types"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

// Writer is a wrapper around an AVFormatContext that provides a higher-level
// interface for writing media files. It embeds an Encoder, giving it Add and
// FrameSize for free — one codec context per stream, opened alongside each
// stream's AVStream in open(). Encode and Flush are overridden (see below) to
// resample/rescale a frame into the exact format its stream's codec expects
// before handing it to the embedded Encoder.
type Writer struct {
	sync.Mutex
	opts
	*Encoder
	format     *profile.Output
	filename   string // The file which Open opens, when it isn't open yet
	output     *ff.AVFormatContext
	avio       *ff.AVIOContextEx    // The I/O of an io.Writer, if it has one
	wait       *interrupt.Interrupt // Stops opening the file, or nil for an io.Writer
	index      map[int]int          // Map of stream id to its index in the output
	sources    map[int]int          // Map of a copied stream's index in its reader to its id
	header     bool                 // Track if header was successfully written (for Close)
	artwork    map[int][]byte       // Map of stream index to artwork data
	resamplers map[int]*Resampler   // Map of stream index to its resampler, if any (audio/video only)
	once       sync.Once
}

//////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// Create a new writer with a file path or URL, and options. A path or URL is as
// FFmpeg takes it, except that a "file://" URL is decoded, so "file:///a%20b.mp4"
// is "/a b.mp4", and can't have a query or fragment. A path whose name starts as
// a URL does, such as "12:30.mp4", is given as "./12:30.mp4".
//
// Without the profile of any stream, the file isn't opened until Open is called
// with them, so one which exists is unchanged until then.
//
// The context's error is returned when it's cancelled first, such as while a
// server doesn't answer. It's only for opening the output, and writing its header.
func Create(ctx context.Context, url string, output *profile.Output, opts ...Opt) (*Writer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	self := new(Writer)

	// Set writer options
	if err := self.opts.apply(opts...); err != nil {
		return nil, err
	}

	// Create the encoder
	encoder, err := NewEncoder(self.writePacket)
	if err != nil {
		return nil, err
	} else {
		self.Encoder = encoder
		self.Encoder.SetHardware(self.opts.device)
	}

	// Check URL and output
	if url == "" || output == nil || output.Context() == nil {
		return nil, gomedia.ErrBadParameter.With("the url is empty, or the output is nil")
	}
	self.format = output
	if err := self.checkArtwork(); err != nil {
		return nil, err
	}

	filename, err := fileurl.Parse(url)
	if err != nil {
		return nil, err
	}

	self.output, err = ff.AVFormat_alloc_output(filename, output.Context())
	if err != nil {
		return nil, err
	}
	self.filename = filename
	if self.wait = interrupt.New(); self.wait == nil {
		return nil, errors.Join(gomedia.ErrInternalError.With("failed to allocate an interrupt"), self.close())
	}
	self.output.SetInterrupt(self.wait.Context())

	// Without streams, the file is only opened, which truncates one which
	// exists, once they're known
	if len(self.streams) == 0 {
		return self, nil
	}
	if err := self.openFile(ctx); err != nil {
		return nil, err
	}
	return self, nil
}

// Create a new writer with an io.Writer and options. Without the profile of
// any stream, nothing is written until Open is called with them.
func NewWriter(w io.Writer, output *profile.Output, opts ...Opt) (*Writer, error) {
	self := new(Writer)

	// Set writer options
	if err := self.opts.apply(opts...); err != nil {
		return nil, err
	}

	// Create the encoder
	encoder, err := NewEncoder(self.writePacket)
	if err != nil {
		return nil, err
	} else {
		self.Encoder = encoder
		self.Encoder.SetHardware(self.opts.device)
	}

	// Check writer and output
	if w == nil || output == nil || output.Context() == nil {
		return nil, gomedia.ErrBadParameter.Withf("writer and output must be non-nil")
	}
	self.format = output
	if err := self.checkArtwork(); err != nil {
		return nil, err
	}

	// Get filename from writer
	var filename string
	if w_, ok := w.(gomedia.NamedWriter); ok {
		filename = w_.Name()
	}

	// Allocate the AVIO context
	avio := ff.AVFormat_avio_alloc_context(ioBufferSize, true, &io_callback{w})
	if avio == nil {
		return nil, gomedia.ErrInternalError.With("failed to allocate avio context")
	}

	// A writer which can't seek says so, or a muxer which rewrites its
	// header in the trailer, such as FLAC's, appends it to the output
	if !seekable(w) {
		avio.SetSeekable(false)
	}

	// Open the output
	if ctx, err := ff.AVFormat_open_writer(avio, output.Context(), filename); err != nil {
		ff.AVFormat_avio_context_free(avio)
		return nil, err
	} else {
		self.output, self.avio = ctx, avio
	}

	// Open the streams, when they're known
	if len(self.streams) == 0 {
		return self, nil
	}
	return self.open()
}

// Close a writer and release resources
func (w *Writer) Close() error {
	var result error

	// Flush every stream first, so any samples not yet forming a full chunk
	// (via its resampler) and any packets still buffered inside its codec
	// (e.g. B-frame reordering delay) are written before the trailer, even
	// if the caller never called Flush itself. A stream the caller already
	// flushed returns io.EOF here - that just means there was nothing left,
	// not a real error.
	//
	// This must happen before the lock below is taken: Flush's packets flow
	// through the embedded Encoder's callback (writePacket), which takes
	// the same lock itself on every call - holding it here too would
	// deadlock.
	w.Lock()
	streams := w.streams
	if !w.header || w.output == nil {
		streams = nil
	}
	w.Unlock()
	for stream := range streams {
		if err := w.Flush(stream); err != nil && !errors.Is(err, io.EOF) {
			result = errors.Join(result, err)
		}
	}

	// Mutex lock to ensure thread safety
	w.Lock()
	defer w.Unlock()
	return errors.Join(result, w.close())
}

// close writes the trailer, and releases resources, with the writer locked, or
// before it's returned from a constructor
func (w *Writer) close() error {
	var result error

	// Write the trailer only if header was successfully written and the
	// context hasn't already been freed by a prior Close call.
	if w.header && w.output != nil {
		// Flush any internally buffered/interleaving packets.
		result = errors.Join(result, ff.AVFormat_interleaved_write_frame(w.output, nil))

		// Write the trailer to the output file
		result = errors.Join(result, ff.AVFormat_write_trailer(w.output))
	}

	// Close the encoder, freeing every codec context it owns. This is
	// independent of the AVFormatContext freed below: Encoder's contexts
	// were never attached to an AVStream, so nothing else could free them.
	if w.Encoder != nil {
		result = errors.Join(result, w.Encoder.Close())
	}

	// Close every stream's resampler, freeing the swr/sws contexts they own -
	// already flushed above, so nothing left to drain here.
	for _, r := range w.resamplers {
		result = errors.Join(result, r.Close())
	}
	w.resamplers = nil

	// Free output resources
	if w.output != nil {
		result = errors.Join(result, ff.AVFormat_close_writer(w.output))
	}
	if w.avio != nil {
		ff.AVFormat_avio_context_free(w.avio)
		w.avio = nil
	}
	if w.wait != nil {
		w.wait.Close()
		w.wait = nil
	}

	// Free resources and clear artwork data
	w.output = nil
	w.header = false
	w.artwork = nil

	// Return any errors
	return result
}

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Open sets up the streams of a writer which was made without any, from the
// profile of each, by its id, opens the file of one which was made with Create,
// and writes the header. The writer is closed when there's an error in setting
// them up.
//
// The context's error is returned, with the writer closed, when it's cancelled
// first, such as while a server doesn't answer. It's only for opening the output,
// and writing its header: an io.Writer isn't stopped.
func (w *Writer) Open(ctx context.Context, streams map[int]profile.Profile) error {
	w.Lock()
	defer w.Unlock()
	if w.output == nil {
		return gomedia.ErrBadParameter.With("the writer is closed")
	} else if len(w.streams) > 0 {
		return gomedia.ErrBadParameter.With("the writer has its streams")
	} else if len(streams) == 0 {
		return gomedia.ErrBadParameter.With("at least one stream must be provided")
	}
	for id, p := range streams {
		if id < 0 {
			return gomedia.ErrBadParameter.Withf("stream %d: the id must be non-negative", id)
		} else if isNil(p) {
			return gomedia.ErrBadParameter.Withf("stream %d: the profile is nil", id)
		} else if codec := p.Codec(); copied(p) == nil && (codec == nil || (codec.Context() == nil && !chooses(p))) {
			return gomedia.ErrBadParameter.Withf("stream %d: the profile has no codec", id)
		}
	}
	w.streams = maps.Clone(streams)
	if w.avio == nil {
		return w.openFile(ctx)
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, w.close())
	}
	_, err := w.open()
	return err
}

// Closed returns true when the writer is closed, so nothing more can be written
func (w *Writer) Closed() bool {
	w.Lock()
	defer w.Unlock()
	return w.output == nil
}

// Output returns the output's format and options, or nil when the writer
// wasn't made with one
func (w *Writer) Output() *profile.Output {
	return w.format
}

// Streams returns the profile of each stream, by its id. When its encoder was chosen,
// it's the one with the encoder and the device. There are none before Open, for a
// writer which was made without any.
func (w *Writer) Streams() map[int]profile.Profile {
	w.Lock()
	defer w.Unlock()
	return maps.Clone(w.streams)
}

// Encode converts f via its stream's resampler (built in open(), if the
// stream is audio/video) into the exact format its codec was opened with,
// then hands the result to the embedded Encoder. Frames for a stream with no
// registered resampler (subtitles) pass straight through.
func (w *Writer) Encode(f frame.Frame) error {
	if f == nil {
		return gomedia.ErrBadParameter.With("nil frame")
	} else if copied(w.streams[f.Stream()]) != nil {
		return gomedia.ErrBadParameter.Withf("stream %d is copied, so it takes packets", f.Stream())
	}
	r, ok := w.resamplers[f.Stream()]
	if !ok {
		return w.Encoder.Encode(f)
	}
	return r.Process(f, w.Encoder.Encode)
}

// WritePacket writes a packet of a stream which is copied, without decoding it:
// one whose profile is a reader's, from its Streams method. Its id in the writer can
// be different: a packet is of the profile whose index is the packet's, so the
// streams are from one reader. A packet of any other stream is left out, so it can be given to Reader.Decode, to
// copy the streams which the writer has:
//
//	err := r.Decode(ctx, w.WritePacket, nil)
//
// The packet isn't changed. Its timestamps are in its reader's time base, and are
// converted to the writer's.
func (w *Writer) WritePacket(packet *ff.AVPacket) error {
	if packet == nil {
		return gomedia.ErrBadParameter.With("nil packet")
	}
	w.Lock()
	id, exists := w.sources[packet.StreamIndex()]
	source, open := copied(w.streams[id]), w.header && w.output != nil
	w.Unlock()
	if !open {
		return gomedia.ErrBadParameter.With("the writer isn't open")
	} else if !exists {
		return nil
	}

	// Writing takes the packet's data, which a decoder may also need
	clone := ff.AVCodec_packet_clone(packet)
	if clone == nil {
		return gomedia.ErrInternalError.With("failed to allocate packet")
	}
	defer ff.AVCodec_packet_free(clone)
	if timebase := source.TimeBase(); timebase != nil {
		clone.SetTimeBase(*timebase)
	}
	clone.SetPos(-1)
	clone.SetStreamIndex(id)
	return w.writePacket(clone)
}

// Flush drains stream's resampler (if any) of any samples not yet forming a
// full frame, then flushes the encoder. Resampler.Process(nil, ...) is
// documented as a no-op for video/passthrough, so this only does real work
// for audio. Safe to call more than once for the same stream - the encoder
// returns io.EOF for a stream already flushed, rather than an error.
func (w *Writer) Flush(stream int) error {
	if copied(w.streams[stream]) != nil {
		return nil
	}
	if r, ok := w.resamplers[stream]; ok {
		if err := r.Process(nil, w.Encoder.Encode); err != nil {
			return err
		}
	}
	return w.Encoder.Flush(stream)
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// artworkTypes are the types of image which a format can have as artwork, for one
// which can't have them all
var artworkTypes = map[string][]string{
	"mp4":      {"jpeg", "png", "bmp"},
	"ipod":     {"jpeg", "png", "bmp"},
	"f4v":      {"jpeg", "png", "bmp"},
	"flac":     {"jpeg", "png", "bmp", "webp"},
	"matroska": {"jpeg", "png", "gif"},
	"wtv":      {"jpeg"},
}

// checkArtwork returns an error when there's artwork which the format can't have.
// It's before the file is opened, so one which exists is as it was: FFmpeg aborts for
// some formats, and writes artwork as a video track, or not at all, in others.
func (w *Writer) checkArtwork() error {
	name, count := w.format.Context().Name(), 0
	for _, m := range w.metadata {
		if m.Key() != gomedia.MetaArtwork {
			continue
		}
		if !w.format.SupportsArtwork() {
			return gomedia.ErrBadParameter.Withf("%s can't have artwork, or can't with these options", name)
		}
		_, format, err := image.DecodeConfig(bytes.NewReader(m.Bytes()))
		if err != nil {
			return gomedia.ErrBadParameter.Withf("failed to decode artwork image: %w", err)
		}
		if types, exists := artworkTypes[name]; exists && !slices.Contains(types, format) {
			return gomedia.ErrBadParameter.Withf("%s can't have %s artwork: it can be %s", name, format, strings.Join(types, ", "))
		}
		if count++; count > 1 && name == "wtv" {
			return gomedia.ErrBadParameter.Withf("%s can only have one image as artwork", name)
		}
	}
	return nil
}

// openFile opens the file, then the streams, unless it's cancelled. The writer is
// closed when there's an error.
func (w *Writer) openFile(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return errors.Join(err, w.close())
	}

	// It's still interrupted when it's closed, which may write to it
	wait := w.wait
	defer wait.Watch(ctx, 0)()
	if err := ff.AVFormat_open_output(w.output, w.filename); err != nil {
		return cmp.Or(ctx.Err(), errors.Join(err, w.close()))
	} else if _, err := w.open(); err != nil {
		return cmp.Or(ctx.Err(), err)
	} else if wait.IsSet() {
		w.close()
		return ctx.Err()
	}
	return nil
}

func (writer *Writer) open() (*Writer, error) {
	var result error

	// Initialize the artwork and resampler maps
	writer.artwork = make(map[int][]byte)
	writer.resamplers = make(map[int]*Resampler)
	writer.index = make(map[int]int, len(writer.streams))
	writer.sources = make(map[int]int)

	// Create streams in a deterministic order (map iteration order is
	// randomized, but stream creation order determines each stream's
	// physical position in the output container)
	ids := make([]int, 0, len(writer.streams))
	for id := range writer.streams {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	// Some formats (e.g. mp4/mov) want the codec to emit extradata for the
	// muxer to store in the header, rather than repeating it in-band in
	// every keyframe packet.
	var codecFlags []ff.AVCodecFlag
	if writer.output.Output().Flags().Is(ff.AVFMT_GLOBALHEADER) {
		codecFlags = append(codecFlags, ff.AV_CODEC_FLAG_GLOBAL_HEADER)
	}

	for _, id := range ids {
		profile := writer.streams[id]

		// A reader's stream has its packets copied, without an encoder
		if source := copied(profile); source != nil {
			result = errors.Join(result, writer.copyStream(id, source))
			continue
		}

		// Create stream
		stream := ff.AVFormat_new_stream(writer.output, profile.Codec().Context())
		if stream == nil {
			result = errors.Join(result, gomedia.ErrInternalError.Withf("failed to allocate stream %d", id))
			continue
		} else {
			// Its index is 0...n-1, whatever its id is
			stream.SetId(id)
			writer.index[id] = stream.Index()
		}

		// Open a codec context for this stream so frames can actually be
		// encoded. This must happen before copying codec parameters below:
		// opening the codec is what generates extradata some codecs need
		// (e.g. OpusHead for libopus, AudioSpecificConfig for aac), and the
		// muxer needs that extradata on the stream, not just the raw
		// parameters the profile requested.
		if err := writer.Encoder.Add(id, profile, codecFlags...); err != nil {
			result = errors.Join(result, err)
			continue
		}
		if chosen, _ := writer.Encoder.Chosen(id); chosen != nil {
			profile = chosen
			writer.streams[id] = chosen
		}

		// Build a resampler for audio/video streams, so Writer.Encode can
		// convert an incoming frame into the exact format this stream's
		// codec was opened with, rather than requiring the caller to do it.
		// profile.Par() (Go-managed) is used here rather than the codec
		// parameters just opened above (C-allocated, freed further down) -
		// the resampler holds onto this pointer for its entire lifetime, so
		// it must not be one that gets freed out from under it.
		switch ff.AVMediaType(profile.Type()) {
		case ff.AVMEDIA_TYPE_AUDIO:
			r, err := newAudioResampler(profile.Par(), writer.Encoder.FrameSize(id))
			if err != nil {
				result = errors.Join(result, err)
				continue
			}
			writer.resamplers[id] = r
		case ff.AVMEDIA_TYPE_VIDEO:
			par := profile.Par()
			s := writer.Encoder.surfaces[id]
			if s != nil {
				par.SetPixelFormat(s.format)
			}
			r, err := newVideoRescaler(par, types.Value(profile.TimeBase()))
			if err != nil {
				result = errors.Join(result, err)
				continue
			}
			r.video.surfaces = s
			writer.resamplers[id] = r
		}

		// Copy codec parameters from the now-opened codec context
		par, err := writer.Encoder.Par(id)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		stream.SetSampleAspectRatio(par.SampleAspectRatio())
		err = ff.AVCodec_parameters_copy(stream.CodecPar(), par)
		ff.AVCodec_parameters_free(par)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}

		// Set timebase if specified. Subtitle profiles have none of their
		// own (no sample/frame rate to derive one from) - give the stream
		// the same default Encoder.Add gave the codec context, so packets
		// built against that timebase need no further rescaling here.
		if timebase := profile.TimeBase(); timebase != nil {
			stream.SetTimeBase(types.Value(timebase))
		} else if ff.AVMediaType(profile.Type()) == ff.AVMEDIA_TYPE_SUBTITLE {
			stream.SetTimeBase(subtitleTimeBase)
		}
	}

	// Bail out if any stream failed to be created
	if result != nil {
		return nil, errors.Join(result, writer.close())
	}

	// Build the format-level options dictionary from the output profile
	dict, err := dictFromOpts(writer.format.Opts)
	if err != nil {
		return nil, errors.Join(err, writer.close())
	}
	defer ff.AVUtil_dict_free(dict)

	// Allocate metadata dictionary
	metadata := ff.AVUtil_dict_alloc()
	if metadata == nil {
		return nil, errors.Join(gomedia.ErrInternalError.With("unable to allocate metadata dictionary"), writer.close())
	}
	// Note: No defer free - ownership transferred to output context via SetMetadata

	// Add metadata entries (but store artwork/chapters for later - artwork
	// needs its own attached-pic stream, and chapters their own array on
	// the container, so neither belongs in the metadata dict)
	var chapters []gomedia.Chapter
	var attached int
	for _, entry := range writer.metadata {
		// Ogg has artwork as a tag
		if entry.Key() == gomedia.MetaArtwork && isOgg(writer.output.Output()) {
			if err := writer.addOggPicture(entry.Bytes()); err != nil {
				ff.AVUtil_dict_free(metadata)
				return nil, errors.Join(err, writer.close())
			}
			continue
		}

		// Matroska has artwork as an attached file
		if entry.Key() == gomedia.MetaArtwork && writer.output.Output().Name() == "matroska" {
			attached++
			if err := writer.attachPicture(entry.Bytes(), attached); err != nil {
				ff.AVUtil_dict_free(metadata)
				return nil, errors.Join(err, writer.close())
			}
			continue
		}

		// Add artwork streams
		if entry.Key() == gomedia.MetaArtwork {
			// Create stream
			stream := ff.AVFormat_new_stream(writer.output, nil)
			if stream == nil {
				return nil, errors.Join(gomedia.ErrInternalError.Withf("failed to allocate stream for artwork"), writer.close())
			} else if config, _, err := image.DecodeConfig(bytes.NewReader(entry.Bytes())); err != nil {
				return nil, errors.Join(gomedia.ErrBadParameter.Withf("failed to decode artwork image: %w", err), writer.close())
			} else {
				stream.CodecPar().SetCodecType(ff.AVMEDIA_TYPE_VIDEO)
				stream.CodecPar().SetCodecID(codecFromImageData(entry.Bytes()))
				stream.CodecPar().SetWidth(config.Width)
				stream.CodecPar().SetHeight(config.Height)
				stream.SetDisposition(ff.AV_DISPOSITION_ATTACHED_PIC)
			}

			// Store the artwork data, keyed by the stream's physical index
			// (its id is never set for artwork streams, so it stays 0)
			key := stream.Index()
			if _, exists := writer.artwork[key]; exists {
				return nil, errors.Join(gomedia.ErrBadParameter.Withf("stream %d already has artwork", key), writer.close())
			} else {
				writer.artwork[key] = entry.Bytes()
			}

			// Continue without adding this entry to the metadata dictionary
			continue
		}

		// Collect chapter markers, written to the container below, after
		// this loop - AVFormat_new_chapters needs the final count up front
		if entry.Key() == gomedia.MetaChapter {
			chapter, ok := entry.Any().(gomedia.Chapter)
			if !ok {
				return nil, errors.Join(gomedia.ErrBadParameter.With("chapter metadata entry's Any() is not a gomedia.Chapter"), writer.close())
			}
			chapters = append(chapters, chapter)
			continue
		}

		// Ignore empty keys and values
		if entry.Key() == "" || entry.Value() == "" {
			continue
		}

		// Set dictionary entry, replacing one with the same key
		if err := ff.AVUtil_dict_set(metadata, entry.Key(), entry.Value(), ff.AV_DICT_NONE); err != nil {
			ff.AVUtil_dict_free(metadata)
			return nil, errors.Join(err, writer.close())
		}
	}

	// A stream which is copied from another format may have tags of its own
	if isOgg(writer.output.Output()) {
		if err := writer.setOggTags(metadata); err != nil {
			ff.AVUtil_dict_free(metadata)
			return nil, errors.Join(err, writer.close())
		}
	}

	// Write chapter markers to the container - this must happen before
	// AVFormat_write_header, for muxers (mov/mp4, mkv, ...) that write
	// chapters in the header rather than the trailer.
	if len(chapters) > 0 {
		cchapters, err := ff.AVFormat_new_chapters(writer.output, len(chapters))
		if err != nil {
			return nil, errors.Join(err, writer.close())
		}
		for i, chapter := range chapters {
			cchapters[i].SetId(int64(i))
			// A time base of 1/time.Second lets Start/End be set directly
			// from a time.Duration's nanosecond count, with no rescaling.
			cchapters[i].SetTimeBase(ff.AVUtil_rational(1, int(time.Second)))
			cchapters[i].SetStart(int64(chapter.Start))
			cchapters[i].SetEnd(int64(chapter.End))

			if len(chapter.Metadata) == 0 {
				continue
			}
			dict := ff.AVUtil_dict_alloc()
			for key, value := range chapter.Metadata {
				if err := ff.AVUtil_dict_set(dict, key, value, ff.AV_DICT_APPEND); err != nil {
					ff.AVUtil_dict_free(dict)
					return nil, errors.Join(err, writer.close())
				}
			}
			// Note: No defer free - ownership transferred via SetMetadata
			cchapters[i].SetMetadata(dict)
		}
	}

	// Write the header, consuming recognized options from the dictionary
	writer.output.SetMetadata(metadata)
	if err := ff.AVFormat_write_header(writer.output, dict); err != nil {
		return nil, errors.Join(err, writer.close())
	} else {
		writer.header = true
	}

	// Any keys left in the dictionary were not recognized by the muxer
	if keys := ff.AVUtil_dict_keys(dict); len(keys) > 0 {
		return nil, errors.Join(gomedia.ErrBadParameter.Withf("invalid output options: %v", keys), writer.close())
	}

	// Return the writer
	return writer, nil
}

// writePacket is the embedded Encoder's packet callback: it muxes every
// packet the encoder produces into the output, rescaling its timestamps from
// the codec's timebase to its stream's, which the muxer may have changed when
// it wrote the header (such as mp4, which uses 1/12800 for 25fps video). A
// nil packet (the encoder's end-of-batch signal) is a no-op.
func (w *Writer) writePacket(packet *ff.AVPacket) error {
	w.Lock()
	defer w.Unlock()

	var result error
	w.once.Do(func() {
		pkt := ff.AVCodec_packet_alloc()
		if pkt == nil {
			result = errors.New("failed to allocate artwork packet")
			return
		}

		// Write artwork packets in a deterministic order (map iteration
		// order is randomized, but stream index order is not)
		indices := make([]int, 0, len(w.artwork))
		for index := range w.artwork {
			indices = append(indices, index)
		}
		sort.Ints(indices)

		for _, index := range indices {
			data := w.artwork[index]

			// Copy artwork data to packet
			if err := ff.AVCodec_packet_from_data(pkt, data); err != nil {
				result = errors.Join(result, err)
			} else {
				pkt.SetStreamIndex(index)
				pkt.SetFlags(ff.AV_PKT_FLAG_KEY)
				if err := ff.AVFormat_write_frame(w.output, pkt); err != nil {
					result = errors.Join(result, err)
				}
			}

			// Release packet memory immediately after writing
			ff.AVCodec_packet_unref(pkt)
		}
		ff.AVCodec_packet_free(pkt)
	})

	if result != nil {
		return result
	} else if packet == nil {
		return nil
	} else if w.output == nil {
		return gomedia.ErrInternalError.With("writer is closed")
	}
	// The encoder gives a packet its stream's id
	index, ok := w.index[packet.StreamIndex()]
	if !ok {
		return gomedia.ErrInternalError.Withf("no stream %d in the output", packet.StreamIndex())
	}
	packet.SetStreamIndex(index)
	if stream := w.output.Stream(packet.StreamIndex()); stream != nil {
		if src, dst := packet.TimeBase(), stream.TimeBase(); src.Num() > 0 && src.Den() > 0 && src != dst {
			ff.AVCodec_packet_rescale_ts(packet, src, dst)
			packet.SetTimeBase(dst)
		}
	}
	return ff.AVFormat_interleaved_write_frame(w.output, packet)
}

// copied returns the reader's stream which a profile is, whose packets are
// copied, or nil for one which is encoded
func copied(p profile.Profile) *profile.StreamProfile {
	source, _ := p.(*profile.StreamProfile)
	return source
}

// copyStream adds a stream for the packets of a reader's stream, with its codec
// parameters, tags and disposition. A data stream without a codec is left out, such
// as a timecode track, which FFmpeg can't write.
func (w *Writer) copyStream(id int, source *profile.StreamProfile) error {
	format, par := w.output.Output(), source.Par()
	if par.CodecID() == ff.AV_CODEC_ID_NONE && par.CodecType() == ff.AVMEDIA_TYPE_DATA {
		return nil
	}
	if other, exists := w.sources[source.Index()]; exists {
		return gomedia.ErrBadParameter.Withf("streams %d and %d both copy stream %d", other, id, source.Index())
	}
	if ff.AVFormat_query_codec(format, par.CodecID(), ff.FF_COMPLIANCE_EXPERIMENTAL) == 0 {
		return gomedia.ErrBadParameter.Withf("stream %d: %s can't have %v", id, w.format.Format, par.CodecID())
	}
	stream := ff.AVFormat_new_stream(w.output, nil)
	if stream == nil {
		return gomedia.ErrInternalError.Withf("failed to allocate stream %d", id)
	}
	stream.SetId(id)
	w.index[id], w.sources[source.Index()] = stream.Index(), id
	if err := ff.AVCodec_parameters_copy(stream.CodecPar(), par); err != nil {
		return err
	}
	if !keepTag(format, par) {
		stream.CodecPar().SetCodecTag(0)
	}

	// FFmpeg doesn't write a stream whose two ratios are different
	stream.SetSampleAspectRatio(source.SampleAspectRatio())
	stream.CodecPar().SetSampleAspectRatio(source.SampleAspectRatio())
	stream.SetAvgFrameRate(source.FrameRate())
	stream.SetDisposition(source.Disposition())
	if timebase := source.TimeBase(); timebase != nil {
		stream.SetTimeBase(*timebase)
	}

	// The stream owns its tags
	tags := ff.AVUtil_dict_alloc()
	for _, tag := range source.Metadata() {
		if isOgg(format) && slices.Contains(containerTags, strings.ToLower(tag.Key())) {
			continue
		}
		if err := ff.AVUtil_dict_set(tags, tag.Key(), tag.Value(), ff.AV_DICT_NONE); err != nil {
			ff.AVUtil_dict_free(tags)
			return err
		}
	}
	stream.SetMetadata(tags)
	return nil
}

// keepTag returns whether a stream's codec tag, such as MP4's "hvc1", is one
// which the format has for its codec. Otherwise the format chooses its own.
func keepTag(format *ff.AVOutputFormat, par *ff.AVCodecParameters) bool {
	tables := format.CodecTags()
	for _, table := range tables {
		if table.ID(par.CodecTag()) == par.CodecID() {
			return true
		}
	}
	return len(tables) == 0
}

// dictFromOpts unmarshals a JSON object of output options into an AVDictionary
// suitable for AVFormat_write_header. Always returns a non-nil dictionary on
// success (empty if raw is empty), which the caller must free.
func dictFromOpts(raw json.RawMessage) (*ff.AVDictionary, error) {
	dict := ff.AVUtil_dict_alloc()
	if len(raw) == 0 {
		return dict, nil
	}

	// Numbers are kept as they're written, rather than as "1e+06"
	var opts map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&opts); err != nil {
		ff.AVUtil_dict_free(dict)
		return nil, gomedia.ErrBadParameter.Withf("invalid output options: %w", err)
	} else if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		ff.AVUtil_dict_free(dict)
		return nil, gomedia.ErrBadParameter.With("invalid output options: there's more after them")
	}

	for key, value := range opts {
		if err := ff.AVUtil_dict_set(dict, key, fmt.Sprint(value), ff.AV_DICT_APPEND); err != nil {
			ff.AVUtil_dict_free(dict)
			return nil, gomedia.ErrBadParameter.Withf("invalid output option %q: %w", key, err)
		}
	}

	return dict, nil
}

// oggPicture is the Ogg tag which artwork is in
const oggPicture = "METADATA_BLOCK_PICTURE"

// isOgg returns whether a format is Ogg, or one of those which are the same with
// another extension
func isOgg(format *ff.AVOutputFormat) bool {
	return slices.Contains([]string{"ogg", "oga", "ogv", "opus", "spx"}, format.Name())
}

// containerTags are the tags of a stream which other formats write themselves, and
// which would be the file's in Ogg
var containerTags = []string{"duration", "encoder", "handler_name", "vendor_id"}

// oggStream returns the stream whose tags are those of an Ogg file, which is its
// first audio stream, or its first stream when there's none
func (w *Writer) oggStream() *ff.AVStream {
	streams := w.output.Streams()
	if i := slices.IndexFunc(streams, func(s *ff.AVStream) bool {
		return s.CodecPar().CodecType() == ff.AVMEDIA_TYPE_AUDIO
	}); i >= 0 {
		return streams[i]
	} else if len(streams) > 0 {
		return streams[0]
	}
	return nil
}

// setOggTags sets the tags of an Ogg file, in place of any the stream has with the
// same keys, which FFmpeg would otherwise keep
func (w *Writer) setOggTags(metadata *ff.AVDictionary) error {
	stream := w.oggStream()
	if stream == nil {
		return nil
	}
	tags := stream.Metadata()
	for _, tag := range ff.AVUtil_dict_entries(metadata) {
		if err := ff.AVUtil_dict_set(tags, tag.Key(), tag.Value(), ff.AV_DICT_NONE); err != nil {
			return err
		}
	}
	stream.SetMetadata(tags)
	return nil
}

// addOggPicture adds artwork to an Ogg file, as a tag of only one stream. FFmpeg
// gives the file's own tags to every stream, which would repeat it.
func (w *Writer) addOggPicture(data []byte) error {
	picture, err := flacPicture(data)
	if err != nil {
		return err
	}
	stream := w.oggStream()
	if stream == nil {
		return gomedia.ErrBadParameter.With("artwork in Ogg needs a stream")
	}
	tags := stream.Metadata()
	if err := ff.AVUtil_dict_set(tags, oggPicture, picture, ff.AV_DICT_MULTIKEY); err != nil {
		return err
	}
	stream.SetMetadata(tags)
	return nil
}

// flacPicture returns an image as FLAC's picture block, in base64, which is the
// value of the tag for a front cover in Ogg
func flacPicture(data []byte) (string, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", gomedia.ErrBadParameter.Withf("failed to decode artwork image: %w", err)
	}
	const frontCover = 3
	mimetype := http.DetectContentType(data)
	block := binary.BigEndian.AppendUint32(nil, frontCover)
	block = binary.BigEndian.AppendUint32(block, uint32(len(mimetype)))
	block = append(block, mimetype...)

	// No description, then the size, and the depth and number of colors, which
	// are zero when they aren't known
	for _, v := range []int{0, config.Width, config.Height, 0, 0, len(data)} {
		block = binary.BigEndian.AppendUint32(block, uint32(v))
	}
	return base64.StdEncoding.EncodeToString(append(block, data...)), nil
}

// attachPicture adds artwork to a Matroska file, as an attached file. The first is
// "cover", which is the name players look for, and FFmpeg only reads these types of
// image as artwork.
func (w *Writer) attachPicture(data []byte, n int) error {
	if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
		return gomedia.ErrBadParameter.Withf("failed to decode artwork image: %w", err)
	}
	mimetype := http.DetectContentType(data)
	ext, exists := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif"}[mimetype]
	if !exists {
		return gomedia.ErrBadParameter.Withf("matroska can't have %s artwork: it can be JPEG, PNG or GIF", mimetype)
	}
	name := "cover"
	if n > 1 {
		name = fmt.Sprintf("cover-%d", n)
	}

	stream := ff.AVFormat_new_stream(w.output, nil)
	if stream == nil {
		return gomedia.ErrInternalError.With("failed to allocate stream for artwork")
	}
	stream.CodecPar().SetCodecType(ff.AVMEDIA_TYPE_ATTACHMENT)
	stream.CodecPar().SetCodecID(codecFromImageData(data))
	if err := stream.CodecPar().SetExtraData(data); err != nil {
		return err
	}

	// The stream owns its tags
	tags := ff.AVUtil_dict_alloc()
	if err := errors.Join(
		ff.AVUtil_dict_set(tags, "filename", name+ext, ff.AV_DICT_NONE),
		ff.AVUtil_dict_set(tags, "mimetype", mimetype, ff.AV_DICT_NONE),
	); err != nil {
		ff.AVUtil_dict_free(tags)
		return err
	}
	stream.SetMetadata(tags)
	return nil
}

// Detect codec ID from image data using content type detection
func codecFromImageData(data []byte) ff.AVCodecID {
	contentType := http.DetectContentType(data)

	switch contentType {
	case "image/jpeg":
		return ff.AV_CODEC_ID_MJPEG
	case "image/png":
		return ff.AV_CODEC_ID_PNG
	case "image/gif":
		return ff.AV_CODEC_ID_GIF
	case "image/bmp":
		return ff.AV_CODEC_ID_BMP
	case "image/webp":
		return ff.AV_CODEC_ID_WEBP
	default:
		// Default to JPEG for unknown image types
		return ff.AV_CODEC_ID_MJPEG
	}
}
