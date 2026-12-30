package reader

import (
	"testing"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
)

func Test_deviceFrameRate(t *testing.T) {
	r := ff.AVUtil_rational
	for name, test := range map[string]struct{ guess, timebase, asked, want ff.AVRational }{
		"guess":               {r(25, 1), r(1, 12800), r(0, 1), r(25, 1)},
		"timebase is a frame": {r(30, 1), r(1, 30), r(0, 1), r(30, 1)},
		"unknown":             {r(0, 1), r(1, 1000), r(0, 1), r(0, 1)},
		"timebase":            {r(1000000, 1), r(1, 1000000), r(0, 1), r(0, 1)},
		"asked":               {r(1000000, 1), r(1, 1000000), r(30, 1), r(30, 1)},
		"nearly asked":        {r(179, 6), r(1, 1000000), r(30, 1), r(30, 1)},
		"not what was asked":  {r(5, 1), r(1, 1000000), r(30, 1), r(5, 1)},
	} {
		assert.Equal(t, test.want, deviceFrameRate(test.guess, test.timebase, test.asked), name)
	}
}

// A stream which isn't from a device keeps its rate when it's also the timebase
func Test_Reader_FrameRate_timebase(t *testing.T) {
	r, err := Open(t.Context(), "testsrc2=size=64x48:rate=1000:duration=0.1", WithInput("lavfi"))
	if err != nil {
		t.Skip("lavfi isn't built in: ", err)
	}
	defer r.Close()
	assert.False(t, r.IsDevice())
	assert.Equal(t, ff.AVUtil_rational(1000, 1), r.FrameRate(0))
}
