package media_test

import (
	"testing"

	// Packages
	media "github.com/mutablelogic/go-media"
	assert "github.com/stretchr/testify/assert"
)

func TestOffsetLimit_Clamp(t *testing.T) {
	for _, test := range []struct{ offset, limit, total, want uint64 }{
		{0, 10, 100, 10}, // Within the total
		{95, 10, 100, 5}, // Part of a page
		{100, 10, 100, 0},
		{200, 10, 100, 0}, // After the end
	} {
		page := media.OffsetLimit{Offset: test.offset, Limit: &test.limit}
		page.Clamp(test.total)
		assert.Equal(t, test.want, *page.Limit, test)
	}

	// Without a limit, there's still none
	var page media.OffsetLimit
	page.Clamp(100)
	assert.Nil(t, page.Limit)
}
