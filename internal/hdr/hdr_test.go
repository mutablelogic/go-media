package hdr_test

import (
	"testing"

	// Packages
	hdr "github.com/mutablelogic/go-media/internal/hdr"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func Test_MasteringDisplay(t *testing.T) {
	for _, text := range []string{
		"G(8500,39850)B(6550,2300)R(35400,14600)WP(15635,16450)L(10000000,50)",
		"G(8500,39850)B(6550,2300)R(35400,14600)WP(15635,16450)",
		"L(40000000,1)",
	} {
		m, err := hdr.ParseMasteringDisplay(text)
		require.NoError(t, err)
		assert.Equal(t, text, hdr.FormatMasteringDisplay(m))
	}
	for _, text := range []string{"", "L(1)", "L(1,2)x", "G(1,2)L(1,2)", "L(99999999999,1)", "L(-1,2)"} {
		_, err := hdr.ParseMasteringDisplay(text)
		assert.Error(t, err, text)
	}
	assert.Empty(t, hdr.FormatMasteringDisplay(nil))
}

func Test_ContentLight(t *testing.T) {
	m, err := hdr.ParseContentLight("1000,400")
	require.NoError(t, err)
	assert.Equal(t, "1000,400", hdr.FormatContentLight(m))
	for _, text := range []string{"", "1000", "1,2,3", "-1,2", "70000,1"} {
		_, err := hdr.ParseContentLight(text)
		assert.Error(t, err, text)
	}
	assert.Empty(t, hdr.FormatContentLight(nil))
}
