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

func TestListChannelLayoutsAll(t *testing.T) {
	require := require.New(t)

	resp := profile.ListChannelLayouts(profile.ChannelLayoutListRequest{})
	require.NotEmpty(resp)
}

func TestListChannelLayoutsFilterName(t *testing.T) {
	require := require.New(t)

	all := profile.ListChannelLayouts(profile.ChannelLayoutListRequest{})
	require.NotEmpty(all)

	name := all[0].Name
	resp := profile.ListChannelLayouts(profile.ChannelLayoutListRequest{Name: types.Ptr(name)})
	require.NotEmpty(resp)
	for _, cl := range resp {
		require.Equal(name, cl.Name)
	}
}

func TestListChannelLayoutsFilterNumChannels(t *testing.T) {
	require := require.New(t)

	resp := profile.ListChannelLayouts(profile.ChannelLayoutListRequest{NumChannels: types.Ptr(uint64(2))})
	require.NotEmpty(resp)
	for _, cl := range resp {
		require.Equal(2, cl.NumChannels)
	}
}

func TestListChannelLayoutsFilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := profile.ListChannelLayouts(profile.ChannelLayoutListRequest{Name: types.Ptr("not-a-real-channel-layout")})
	require.Empty(resp)
}
