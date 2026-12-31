package player

import "time"

////////////////////////////////////////////////////////////////////////////////
// TYPES

// clock is the position which is playing. It goes on by itself, as the sound's position
// is only known in steps, and is corrected towards that.
type clock struct {
	base    time.Duration
	at      time.Time // when it was at base
	stopped bool
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// Further from the sound than this, the clock jumps to it
	maxDrift = 150 * time.Millisecond

	// The most of the sound which a device takes at a time
	maxStep = 250 * time.Millisecond

	// Nearer than this, the clock takes a part of the difference
	driftGain = 10
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

func (c *clock) time(now time.Time) time.Duration {
	if c.stopped {
		return c.base
	}
	return c.base + now.Sub(c.at)
}

func (c *clock) set(d time.Duration, now time.Time) {
	c.base, c.at = d, now
}

// stop holds the clock where it is, or lets it go on from there
func (c *clock) stop(stopped bool, now time.Time) {
	c.set(c.time(now), now)
	c.stopped = stopped
}

// correct moves the clock towards the position of the sound, which its device has just
// taken more of. before and after are the positions of the end of what it had taken: what
// is heard then is the end of what it had.
func (c *clock) correct(before, after time.Duration, now time.Time) {
	heard := before
	if step := after - before; step < 0 || step > maxStep {
		heard = after
	}
	if diff := heard - c.time(now); diff > maxDrift || diff < -maxDrift {
		c.set(heard, now)
	} else {
		c.set(c.time(now)+diff/driftGain, now)
	}
}
