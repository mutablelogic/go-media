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

func TestListSampleFormatsAll(t *testing.T) {
	require := require.New(t)

	resp := profile.ListSampleFormats(profile.SampleFormatListRequest{})
	require.NotEmpty(resp)
}

func TestListSampleFormatsFilterName(t *testing.T) {
	require := require.New(t)

	all := profile.ListSampleFormats(profile.SampleFormatListRequest{})
	require.NotEmpty(all)

	name := all[0].Name
	resp := profile.ListSampleFormats(profile.SampleFormatListRequest{Name: types.Ptr(name)})
	require.NotEmpty(resp)
	for _, sf := range resp {
		require.Equal(name, sf.Name)
	}
}

func TestListSampleFormatsFilterIsPlanar(t *testing.T) {
	require := require.New(t)

	resp := profile.ListSampleFormats(profile.SampleFormatListRequest{IsPlanar: types.Ptr(true)})
	require.NotEmpty(resp)
	for _, sf := range resp {
		require.True(sf.IsPlanar)
	}
}

func TestListSampleFormatsFilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := profile.ListSampleFormats(profile.SampleFormatListRequest{Name: types.Ptr("not-a-real-sample-format")})
	require.Empty(resp)
}
