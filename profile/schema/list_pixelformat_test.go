package schema_test

import (
	"testing"

	// Packages
	schema "github.com/mutablelogic/go-media/profile/schema"
	types "github.com/mutablelogic/go-server/pkg/types"
	require "github.com/stretchr/testify/require"
)

///////////////////////////////////////////////////////////////////////////////
// TESTS

func TestListPixelFormatsAll(t *testing.T) {
	require := require.New(t)

	resp := schema.ListPixelFormats(schema.PixelFormatListRequest{})
	require.NotEmpty(resp)
}

func TestListPixelFormatsFilterName(t *testing.T) {
	require := require.New(t)

	all := schema.ListPixelFormats(schema.PixelFormatListRequest{})
	require.NotEmpty(all)

	name := all[0].Name
	resp := schema.ListPixelFormats(schema.PixelFormatListRequest{Name: types.Ptr(name)})
	require.NotEmpty(resp)
	for _, pf := range resp {
		require.Equal(name, pf.Name)
	}
}

func TestListPixelFormatsFilterNumPlanes(t *testing.T) {
	require := require.New(t)

	resp := schema.ListPixelFormats(schema.PixelFormatListRequest{NumPlanes: types.Ptr(uint64(1))})
	require.NotEmpty(resp)
	for _, pf := range resp {
		require.Equal(1, pf.NumPlanes)
	}
}

func TestListPixelFormatsFilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := schema.ListPixelFormats(schema.PixelFormatListRequest{Name: types.Ptr("not-a-real-pixel-format")})
	require.Empty(resp)
}
