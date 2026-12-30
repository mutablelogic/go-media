package reader

import (
	"path/filepath"
	"testing"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func Test_newOrientation(t *testing.T) {
	const one = 1 << 16
	for name, test := range map[string]struct {
		a, b, c, d int32
		want       orientation
	}{
		"as stored":          {one, 0, 0, one, orientation{}},
		"mirrored":           {-one, 0, 0, one, orientation{true, 0}},
		"upside down mirror": {one, 0, 0, -one, orientation{true, 180}},
		"half turn":          {-one, 0, 0, -one, orientation{false, 180}},
		"clockwise":          {0, one, -one, 0, orientation{false, 90}},
		"counterclockwise":   {0, -one, one, 0, orientation{false, 270}},
		"clockwise mirrored": {0, -one, -one, 0, orientation{true, 90}},
		"counter mirrored":   {0, one, one, 0, orientation{true, 270}},
		"scaled":             {0, 2 * one, -one, 0, orientation{false, 90}},
		"nearly clockwise":   {500, one, -one, 500, orientation{false, 90}},
		"an eighth of turn":  {one, one, -one, one, orientation{}},
		"empty":              {0, 0, 0, 0, orientation{}},
	} {
		assert.Equal(t, test.want, newOrientation([9]int32{test.a, test.b, 0, test.c, test.d, 0, 0, 0, 1 << 30}), name)
	}
}

// Everything which is played is read after looking for the first picture was stopped
func Test_rewind(t *testing.T) {
	for _, name := range []string{"sample.mp4", "streams.mkv", "programs.ts"} {
		t.Run(name, func(t *testing.T) {
			r, err := Open(t.Context(), filepath.Join("..", "etc", "test", name))
			require.NoError(t, err)
			defer r.Close()
			read := func() (result []string) {
				err := r.Decode(t.Context(), func(p *Packet) error {
					// What's before zero isn't played, and Matroska seeks past it
					if p.Pts() >= 0 {
						result = append(result, string(p.Bytes()))
					}
					return nil
				}, nil)
				require.NoError(t, err)
				return result
			}
			packet := ff.AVCodec_packet_alloc()
			require.NoError(t, r.readInput(t.Context(), packet))
			r.ahead = append(r.ahead, packet)
			r.interrupted = true
			r.rewind(0)
			assert.False(t, r.interrupted)
			got := read()

			other, err := Open(t.Context(), filepath.Join("..", "etc", "test", name))
			require.NoError(t, err)
			defer other.Close()
			r = other
			assert.Equal(t, read(), got)
		})
	}
}
