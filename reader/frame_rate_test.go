package reader

import (
	"testing"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
)

func Test_frameRate(t *testing.T) {
	r := ff.AVUtil_rational
	for name, test := range map[string]struct{ guess, timebase, asked, want ff.AVRational }{
		"file":                {r(25, 1), r(1, 12800), r(0, 1), r(25, 1)},
		"timebase is a frame": {r(30, 1), r(1, 30), r(0, 1), r(30, 1)},
		"unknown":             {r(0, 1), r(1, 1000), r(0, 1), r(0, 1)},
		"timebase":            {r(1000000, 1), r(1, 1000000), r(0, 1), r(0, 1)},
		"asked":               {r(1000000, 1), r(1, 1000000), r(30, 1), r(30, 1)},
		"nearly asked":        {r(179, 6), r(1, 1000000), r(30, 1), r(30, 1)},
		"not what was asked":  {r(5, 1), r(1, 1000000), r(30, 1), r(5, 1)},
	} {
		assert.Equal(t, test.want, frameRate(test.guess, test.timebase, test.asked), name)
	}
}
