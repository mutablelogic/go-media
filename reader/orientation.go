package reader

import (
	"context"
	"errors"
	"io"
	"math"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hdr "github.com/mutablelogic/go-media/internal/hdr"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// picture is what's from a stream's first picture, when it was found
type picture struct {
	orientation
	mastering *string // The HDR10 metadata, as profile.Color has it, or nil
	light     *string
	found     bool
}

// seekPoint is where a stream was seeked to, in its timebase
type seekPoint struct {
	stream int
	ts     int64
}

// orientation is how a stored picture becomes the one which is displayed
type orientation struct {
	mirrored bool // Left to right, first
	rotation int  // Then clockwise: 0, 90, 180 or 270 degrees
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// maxAhead is how many packets are read to find a stream's first picture
	maxAhead = 1000
)

// maxAheadTime is how long reading them can take, such as from a network, without a
// context
var maxAheadTime = 5 * time.Second

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Rotation returns how a video stream's pictures are rotated to be displayed
// upright, in degrees clockwise: 0, 90, 180 or 270, after they're mirrored when
// Mirrored returns true. It's 0 for an angle which isn't a quarter turn.
//
// It's from the container, such as for a video from a phone, or else from the first
// picture, such as a photo's EXIF orientation. That one is decoded the first time,
// and what's read is kept for Decode. It isn't when the input can't seek, such as a
// device or a live stream, or while Decode is reading. It gives up on a network after
// five seconds, and Decode may then need a Seek first: see LookAhead.
func (r *Reader) Rotation(stream int) int {
	return r.orientation(stream).rotation
}

// Mirrored returns whether a video stream's pictures are mirrored left to right to be
// displayed, before they're rotated, such as for some cameras which face the user.
// It's from where Rotation is.
func (r *Reader) Mirrored(stream int) bool {
	return r.orientation(stream).mirrored
}

// Color returns the color of a video stream, without what isn't known. The HDR10
// metadata of video whose transfer is HDR is from the container, or else from the first
// picture, which is looked for as Rotation does.
func (r *Reader) Color(stream int) profile.Color {
	if r.input == nil {
		return profile.Color{}
	}
	ctx := r.input.Stream(stream)
	if ctx == nil || ctx.CodecPar().CodecType() != ff.AVMEDIA_TYPE_VIDEO {
		return profile.Color{}
	}
	color := profile.NewColor(ctx.CodecPar())
	if r.hasPicture(stream) && lacksHDR(color) {
		p := r.picture(stream)
		if color.MasteringDisplay == nil {
			color.MasteringDisplay = p.mastering
		}
		if color.ContentLight == nil {
			color.ContentLight = p.light
		}
	}
	return color
}

// LookAhead decodes a video stream's first picture when Rotation, Mirrored or Color need it,
// and keeps what it reads for Decode. They do so themselves, but it waits for a network
// until the context is cancelled, and returns its error, after which the reader needs a
// Seek. It isn't an error when there's no picture.
func (r *Reader) LookAhead(ctx context.Context, stream int) error {
	if err := ctx.Err(); err != nil {
		return err
	} else if r.input == nil {
		return gomedia.ErrInternalError.With("reader is closed")
	} else if !r.hasPicture(stream) {
		return nil
	}
	par := r.input.Stream(stream).CodecPar()
	if _, ok := par.DisplayMatrix(); ok && !lacksHDR(profile.NewColor(par)) {
		return nil
	}
	_, err := r.look(ctx, stream, false)
	return err
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func (r *Reader) orientation(stream int) orientation {
	if r.input == nil {
		return orientation{}
	}
	if ctx := r.input.Stream(stream); ctx == nil {
		return orientation{}
	} else if matrix, ok := ctx.CodecPar().DisplayMatrix(); ok {
		return newOrientation(matrix)
	} else if !r.hasPicture(stream) {
		return orientation{}
	}
	return r.picture(stream).orientation
}

// lacksHDR returns whether video is HDR, without all of its HDR10 metadata
func lacksHDR(color profile.Color) bool {
	return color.IsHDR() && (color.MasteringDisplay == nil || color.ContentLight == nil)
}

// picture returns what's from a stream's first picture, unless it takes too long
func (r *Reader) picture(stream int) picture {
	ctx, cancel := context.WithTimeout(context.Background(), maxAheadTime)
	defer cancel()
	result, _ := r.look(ctx, stream, true)
	return result
}

// hasPicture returns whether a stream is video, and not artwork
func (r *Reader) hasPicture(stream int) bool {
	ctx := r.input.Stream(stream)
	return ctx != nil && ctx.CodecPar().CodecType() == ff.AVMEDIA_TYPE_VIDEO && !ctx.Disposition().Is(ff.AV_DISPOSITION_ATTACHED_PIC)
}

// look returns what's from a stream's first picture, which is only looked for once,
// or the context's error when it's cancelled first. When it's the reader's own context,
// that there's none is remembered too, and it goes back to where it was.
func (r *Reader) look(ctx context.Context, stream int, own bool) (picture, error) {
	r.looking.Lock()
	defer r.looking.Unlock()
	if result, exists := r.pictures[stream]; exists && (result.found || own) {
		return result, nil
	} else if !r.TryLock() {
		return picture{}, nil
	}
	defer r.Unlock()
	if r.input == nil || r.interrupted || !r.seekable() {
		return picture{}, nil
	}
	if r.skips.streams[stream] && r.goBack(ctx, stream) != nil {
		return picture{}, nil
	}
	result := r.lookAhead(ctx, stream)
	if r.interrupted && !own {
		return result, ctx.Err()
	} else if r.interrupted && !r.begun {
		r.rewind(stream)
	}
	if r.pictures == nil {
		r.pictures = make(map[int]picture)
	}
	r.pictures[stream] = result
	return result, nil
}

// seekable returns whether the input can go back to its start, so that it isn't live
func (r *Reader) seekable() bool {
	if format := r.input.Input(); format != nil && format.Name() == "image2" {
		// It opens its files itself
		return true
	}
	return !r.IsDevice() && r.input.Seekable()
}

// lookAhead decodes a stream's next keyframe, and returns what's from it. The
// packets which are read are kept, to be read again.
func (r *Reader) lookAhead(ctx context.Context, stream int) (result picture) {
	decoder, err := NewDecoder(func(f frame.Frame) error {
		result.found = true
		raw := f.(*frame.VideoFrame).AVFrame
		if matrix, ok := ff.AVUtil_frame_display_matrix(raw); ok {
			result.orientation = newOrientation(matrix)
		}
		if text := hdr.FormatMasteringDisplay(ff.AVUtil_frame_mastering_display(raw)); text != "" {
			result.mastering = &text
		}
		if text := hdr.FormatContentLight(ff.AVUtil_frame_content_light(raw)); text != "" {
			result.light = &text
		}
		return io.EOF
	})
	if err != nil {
		return result
	}
	defer decoder.close()
	if err := decoder.Add(stream); err != nil {
		return result
	} else if err := decoder.open(r.input); err != nil {
		return result
	}

	defer r.watch(ctx)()
	for i := 0; i < maxAhead && !result.found; i++ {
		if i == len(r.ahead) {
			packet := ff.AVCodec_packet_alloc()
			if packet == nil {
				break
			} else if err := r.readInput(ctx, packet); err != nil {
				ff.AVCodec_packet_free(packet)
				break
			}
			r.ahead = append(r.ahead, packet)
		}
		packet := r.ahead[i]
		if packet.StreamIndex() != stream || packet.Flags()&ff.AV_PKT_FLAG_KEY == 0 {
			continue
		}

		// Its picture, without waiting for those which are displayed before it
		if err := decoder.decode(ctx, stream, packet); err == nil {
			err = decoder.decode(ctx, stream, nil)
			if err != nil && !errors.Is(err, io.EOF) {
				break
			}
		} else if !errors.Is(err, io.EOF) {
			break
		}
		ff.AVCodec_flush_buffers(decoder.codecs[stream])
	}
	return result
}

// rewind goes back to the last Seek, or the start, after a read was stopped, or leaves
// the reader needing a Seek when it can't, such as when that waits too
func (r *Reader) rewind(stream int) {
	ctx, cancel := context.WithTimeout(context.Background(), maxAheadTime)
	defer cancel()
	defer r.watch(ctx)()

	ts, flags := int64(0), ff.AVSEEK_FLAG_BACKWARD
	if r.sought != nil {
		stream, ts = r.sought.stream, r.sought.ts
	} else if name := r.input.Input().Name(); name == "mpegts" || name == "mpeg" {
		// They have no index, and seeking by time may miss the first keyframe
		flags = ff.AVSEEK_FLAG_BYTE
	} else if start := r.input.StartTime(); start > 0 {
		// Not when it isn't known, as that's negative
		ts = ff.AVUtil_rational_rescale_q(start, ff.AVUtil_rational(1, ff.AV_TIME_BASE), r.input.Stream(stream).TimeBase())
	}
	r.dropAhead()
	r.input.ClearError()
	err := ff.AVFormat_seek_frame(r.input, stream, ts, flags)
	r.interrupted, r.skips = err != nil || r.wait.IsSet(), skips{}
}

// dropAhead frees the packets which were kept by lookAhead
func (r *Reader) dropAhead() {
	for _, packet := range r.ahead {
		ff.AVCodec_packet_free(packet)
	}
	r.ahead = nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// newOrientation returns the orientation of a display matrix, which is as it's stored
// for an angle which isn't within a degree of a quarter turn
func newOrientation(matrix [9]int32) orientation {
	// A pixel at x, y is displayed at ax+cy, bx+dy
	a, b, c, d := float64(matrix[0]), float64(matrix[1]), float64(matrix[3]), float64(matrix[4])
	along, across := min(math.Abs(a), math.Abs(d)), min(math.Abs(b), math.Abs(c))
	near := math.Tan(math.Pi / 180)
	switch {
	case along > 0 && max(math.Abs(b), math.Abs(c)) <= along*near:
		if d < 0 {
			return orientation{mirrored: a > 0, rotation: 180}
		}
		return orientation{mirrored: a < 0}
	case across > 0 && max(math.Abs(a), math.Abs(d)) <= across*near:
		if c < 0 {
			return orientation{mirrored: b < 0, rotation: 90}
		}
		return orientation{mirrored: b > 0, rotation: 270}
	}
	return orientation{}
}
