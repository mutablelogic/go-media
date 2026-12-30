package graph

import (
	"testing"

	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
	assert "github.com/stretchr/testify/assert"
)

func Test_uprightFilters(t *testing.T) {
	hflip, vflip, copied := schema.Opt("hflip", ""), schema.Opt("vflip", ""), schema.Opt("copy", "")
	transpose := func(dir string) schema.Option { return schema.Opt("transpose", dir) }
	for _, test := range []struct {
		mirrored bool
		rotation int
		want     []schema.Option
	}{
		{false, 0, nil},
		{false, 90, []schema.Option{transpose("clock")}},
		{false, 180, []schema.Option{hflip, vflip}},
		{false, 270, []schema.Option{transpose("cclock")}},
		{true, 0, []schema.Option{hflip}},
		{true, 90, []schema.Option{transpose("clock_flip")}},
		{true, 180, []schema.Option{vflip, copied}},
		{true, 270, []schema.Option{transpose("cclock_flip")}},
	} {
		assert.Equal(t, test.want, uprightFilters(test.mirrored, test.rotation), "%v %d", test.mirrored, test.rotation)
	}
}
