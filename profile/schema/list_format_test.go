package schema_test

import (
	"strings"
	"testing"

	// Packages
	schema "github.com/mutablelogic/go-media/profile/schema"
	types "github.com/mutablelogic/go-server/pkg/types"
	require "github.com/stretchr/testify/require"
)

///////////////////////////////////////////////////////////////////////////////
// TESTS

func TestListFormats_FilterByName(t *testing.T) {
	require := require.New(t)

	resp := schema.ListFormats(schema.FormatListRequest{Name: types.Ptr("mp4")})
	require.NotEmpty(resp)
	for _, format := range resp {
		// Name is comma-joined when a format has more than one (e.g. the mp4
		// demuxer is "mov,mp4,m4a,3gp,3g2,mj2"), so the filter matches any one
		// token rather than the field as a whole - same as Ext/Type below.
		tokens := strings.Split(format.Name, ",")
		found := false
		for _, token := range tokens {
			if strings.EqualFold(strings.TrimSpace(token), "mp4") {
				found = true
				break
			}
		}
		require.True(found, "format name %q does not contain token \"mp4\"", format.Name)
	}
}

func TestListFormats_FilterByExt(t *testing.T) {
	require := require.New(t)

	resp := schema.ListFormats(schema.FormatListRequest{Ext: types.Ptr("mp4")})
	require.NotEmpty(resp)
	for _, format := range resp {
		require.Contains(format.Ext, "mp4")
	}
}

func TestListFormats_FilterByType(t *testing.T) {
	require := require.New(t)

	resp := schema.ListFormats(schema.FormatListRequest{Type: types.Ptr("video/mp4")})
	require.NotEmpty(resp)
	for _, format := range resp {
		require.Contains(format.Type, "video/mp4")
	}
}

func TestListFormats_FilterNoMatch(t *testing.T) {
	require := require.New(t)

	resp := schema.ListFormats(schema.FormatListRequest{Name: types.Ptr("not-a-real-format")})
	require.Empty(resp)
}

func TestListFormats_NoFilterReturnsMultiple(t *testing.T) {
	require := require.New(t)

	resp := schema.ListFormats(schema.FormatListRequest{})
	require.Greater(len(resp), 1)
}

func TestListFormats_ExcludesDevices(t *testing.T) {
	require := require.New(t)

	resp := schema.ListFormats(schema.FormatListRequest{})
	for _, format := range resp {
		devices := schema.ListDevices(schema.DeviceListRequest{Format: types.Ptr(format.Name)})
		require.Empty(devices, "format %q should not be a device format", format.Name)
	}
}
