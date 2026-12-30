package profile_test

import (
	"testing"

	// Packages
	types "github.com/mutablelogic/go-media/internal/types"
	profile "github.com/mutablelogic/go-media/profile"
	require "github.com/stretchr/testify/require"
)

///////////////////////////////////////////////////////////////////////////////
// TESTS

func TestListPixelFormatsAll(t *testing.T) {
	require := require.New(t)

	resp := profile.ListPixelFormats(profile.PixelFormatListRequest{})
	require.NotEmpty(resp)
}

func TestListPixelFormatsFilterName(t *testing.T) {
	require := require.New(t)

	all := profile.ListPixelFormats(profile.PixelFormatListRequest{})
	require.NotEmpty(all)

	name := all[0].Name
	resp := profile.ListPixelFormats(profile.PixelFormatListRequest{Name: types.Ptr(name)})
	require.NotEmpty(resp)
	for _, pf := range resp {
		require.Equal(name, pf.Name)
	}
}

func TestListPixelFormatsFilterNumPlanes(t *testing.T) {
	require := require.New(t)

	resp := profile.ListPixelFormats(profile.PixelFormatListRequest{NumPlanes: types.Ptr(uint64(1))})
	require.NotEmpty(resp)
	for _, pf := range resp {
		require.Equal(1, pf.NumPlanes)
	}
}

func TestListPixelFormatsFilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := profile.ListPixelFormats(profile.PixelFormatListRequest{Name: types.Ptr("not-a-real-pixel-format")})
	require.Empty(resp)
}
