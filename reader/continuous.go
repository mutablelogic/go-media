package reader

import (
	"time"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// continuity moves the timestamps of packets after a jump, so that they carry on
// from those before it
type continuity struct {
	streams map[int]*position
	offset  time.Duration // Since the last jump
	newest  time.Duration // Of any stream, after its offset
}

// position is where a stream is. The last packets of one stream from before a jump
// may be read after the first of another from after it, so each has an offset.
type position struct {
	offset time.Duration
	last   time.Duration // After the offset
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// maxJump is the longest time without a packet of any stream which isn't
	// taken as a jump
	maxJump = 10 * time.Second

	// jumpGap is the time between the last packet before a jump, and the first
	// after it
	jumpGap = 40 * time.Millisecond

	// maxApart is the longest time between two streams' packets which are read
	// together
	maxApart = time.Second
)

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// move changes a packet's timestamps, when there has been a jump. The packets of
// a stream never go backwards, and when they jump forwards, they're compared with
// those of every stream, as a stream such as subtitles may have few packets.
func (c *continuity) move(r *Reader, packet *Packet) {
	at, known := r.PacketTime(packet)
	if !known {
		return
	}
	s, exists := c.streams[packet.StreamIndex()]
	if !exists {
		if c.streams == nil {
			c.streams, c.newest = make(map[int]*position), at
		}
		s = &position{offset: c.offset, last: at + c.offset}
		c.streams[packet.StreamIndex()] = s
	}

	// A stream has the offset since the last jump once its packets are from after
	// it, so the streams stay in time with each other
	apart := func(offset time.Duration) time.Duration { return (at + offset - c.newest).Abs() }
	if s.offset != c.offset && at+c.offset >= s.last && apart(c.offset) <= apart(s.offset)+maxApart {
		s.offset = c.offset
	}
	if to := at + s.offset; to < s.last || to > c.newest+maxJump {
		c.offset = c.newest + jumpGap - at
		s.offset = c.offset
	}
	s.last = at + s.offset
	c.newest = max(c.newest, s.last)
	if s.offset == 0 {
		return
	}

	delta := ff.AVUtil_rational_rescale_q(int64(s.offset), ff.AVUtil_rational(1, int(time.Second)), r.input.Stream(packet.StreamIndex()).TimeBase())
	if pts := packet.Pts(); pts != int64(ff.AV_NOPTS_VALUE) {
		packet.SetPts(pts + delta)
	}
	if dts := packet.Dts(); dts != int64(ff.AV_NOPTS_VALUE) {
		packet.SetDts(dts + delta)
	}
}
