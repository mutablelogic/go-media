package graph

import (
	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

// PlacelessFilters are for tests
var PlacelessFilters = placelessFilters

// Settle returns a source's frames as its pool has them, which the function is called with
func Settle(pool *ff.AVBufferRef, timebase ff.AVRational, frames []*frame.VideoFrame, fn func(i int, f *frame.VideoFrame) error) error {
	p := &sourcePad{pool: pool, timebase: timebase}
	defer p.close()
	for i, f := range frames {
		got, err := p.settle(f)
		if err != nil {
			return err
		}
		err = fn(i, got)
		if got != f {
			got.Close()
		}
		if err != nil {
			return err
		}
	}
	return nil
}
