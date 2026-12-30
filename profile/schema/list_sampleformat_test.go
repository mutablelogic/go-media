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

func TestListSampleFormatsAll(t *testing.T) {
	require := require.New(t)

	resp := schema.ListSampleFormats(schema.SampleFormatListRequest{})
	require.NotEmpty(resp)
}

func TestListSampleFormatsFilterName(t *testing.T) {
	require := require.New(t)

	all := schema.ListSampleFormats(schema.SampleFormatListRequest{})
	require.NotEmpty(all)

	name := all[0].Name
	resp := schema.ListSampleFormats(schema.SampleFormatListRequest{Name: types.Ptr(name)})
	require.NotEmpty(resp)
	for _, sf := range resp {
		require.Equal(name, sf.Name)
	}
}

func TestListSampleFormatsFilterIsPlanar(t *testing.T) {
	require := require.New(t)

	resp := schema.ListSampleFormats(schema.SampleFormatListRequest{IsPlanar: types.Ptr(true)})
	require.NotEmpty(resp)
	for _, sf := range resp {
		require.True(sf.IsPlanar)
	}
}

func TestListSampleFormatsFilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := schema.ListSampleFormats(schema.SampleFormatListRequest{Name: types.Ptr("not-a-real-sample-format")})
	require.Empty(resp)
}
