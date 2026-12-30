package graph

import (
	"testing"

	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
	assert "github.com/stretchr/testify/assert"
)

func Test_uprightFilters(t *testing.T) {
	const one = 1 << 16
	hflip, vflip := schema.Opt("hflip", ""), schema.Opt("vflip", "")
	transpose := func(dir string) []schema.Option {
		return []schema.Option{schema.Opt("transpose", dir)}
	}
	for name, test := range map[string]struct {
		a, b, c, d int32
		want       []schema.Option
	}{
		"as stored":          {one, 0, 0, one, nil},
		"mirrored":           {-one, 0, 0, one, []schema.Option{hflip}},
		"upside down mirror": {one, 0, 0, -one, []schema.Option{vflip, schema.Opt("copy", "")}},
		"half turn":          {-one, 0, 0, -one, []schema.Option{hflip, vflip}},
		"clockwise":          {0, one, -one, 0, transpose("clock")},
		"counterclockwise":   {0, -one, one, 0, transpose("cclock")},
		"clockwise mirrored": {0, -one, -one, 0, transpose("clock_flip")},
		"counter mirrored":   {0, one, one, 0, transpose("cclock_flip")},
		"scaled":             {0, 2 * one, -one, 0, transpose("clock")},
		"nearly clockwise":   {500, one, -one, 500, transpose("clock")},
		"an eighth of turn":  {one, one, -one, one, nil},
		"empty":              {0, 0, 0, 0, nil},
	} {
		assert.Equal(t, test.want, uprightFilters([9]int32{test.a, test.b, 0, test.c, test.d, 0, 0, 0, 1 << 30}), name)
	}
}
