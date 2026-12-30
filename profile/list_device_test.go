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

func TestListDevicesAll(t *testing.T) {
	require := require.New(t)

	// Device availability is host-dependent (CI runners may have none), so
	// this only checks the call succeeds and returns internally-consistent data.
	resp := profile.ListDevices(profile.DeviceListRequest{})
	for _, d := range resp {
		require.NotEmpty(d.Format)
		require.NotEmpty(d.Name)
		require.True(d.IsInput || d.IsOutput)
	}
}

func TestListDevicesFilterFormat(t *testing.T) {
	require := require.New(t)

	all := profile.ListDevices(profile.DeviceListRequest{})
	if len(all) == 0 {
		t.Skip("no devices available on this host")
	}

	format := all[0].Format
	resp := profile.ListDevices(profile.DeviceListRequest{Format: types.Ptr(format)})
	require.NotEmpty(resp)
	for _, d := range resp {
		require.Equal(format, d.Format)
	}
}

func TestListDevicesFilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := profile.ListDevices(profile.DeviceListRequest{Name: types.Ptr("not-a-real-device")})
	require.Empty(resp)
}
