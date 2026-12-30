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

func TestListChannelLayoutsAll(t *testing.T) {
	require := require.New(t)

	resp := schema.ListChannelLayouts(schema.ChannelLayoutListRequest{})
	require.NotEmpty(resp)
}

func TestListChannelLayoutsFilterName(t *testing.T) {
	require := require.New(t)

	all := schema.ListChannelLayouts(schema.ChannelLayoutListRequest{})
	require.NotEmpty(all)

	name := all[0].Name
	resp := schema.ListChannelLayouts(schema.ChannelLayoutListRequest{Name: types.Ptr(name)})
	require.NotEmpty(resp)
	for _, cl := range resp {
		require.Equal(name, cl.Name)
	}
}

func TestListChannelLayoutsFilterNumChannels(t *testing.T) {
	require := require.New(t)

	resp := schema.ListChannelLayouts(schema.ChannelLayoutListRequest{NumChannels: types.Ptr(uint64(2))})
	require.NotEmpty(resp)
	for _, cl := range resp {
		require.Equal(2, cl.NumChannels)
	}
}

func TestListChannelLayoutsFilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := schema.ListChannelLayouts(schema.ChannelLayoutListRequest{Name: types.Ptr("not-a-real-channel-layout")})
	require.Empty(resp)
}
