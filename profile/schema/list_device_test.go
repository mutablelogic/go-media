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

func TestListDevicesAll(t *testing.T) {
	require := require.New(t)

	// Device availability is host-dependent (CI runners may have none), so
	// this only checks the call succeeds and returns internally-consistent data.
	resp := schema.ListDevices(schema.DeviceListRequest{})
	for _, d := range resp {
		require.NotEmpty(d.Format)
		require.NotEmpty(d.Name)
		require.True(d.IsInput || d.IsOutput)
	}
}

func TestListDevicesFilterFormat(t *testing.T) {
	require := require.New(t)

	all := schema.ListDevices(schema.DeviceListRequest{})
	if len(all) == 0 {
		t.Skip("no devices available on this host")
	}

	format := all[0].Format
	resp := schema.ListDevices(schema.DeviceListRequest{Format: types.Ptr(format)})
	require.NotEmpty(resp)
	for _, d := range resp {
		require.Equal(format, d.Format)
	}
}

func TestListDevicesFilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := schema.ListDevices(schema.DeviceListRequest{Name: types.Ptr("not-a-real-device")})
	require.Empty(resp)
}
