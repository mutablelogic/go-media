package reader

import "time"

// SetAheadTime sets how long looking for a stream's first picture can take, and returns
// a function which sets it back
func SetAheadTime(d time.Duration) func() {
	was := maxAheadTime
	maxAheadTime = d
	return func() { maxAheadTime = was }
}
