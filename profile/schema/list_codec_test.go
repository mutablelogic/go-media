package schema_test

import (
	"testing"

	// Packages
	schema "github.com/mutablelogic/go-media/profile/schema"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	types "github.com/mutablelogic/go-server/pkg/types"
	require "github.com/stretchr/testify/require"
)

///////////////////////////////////////////////////////////////////////////////
// TESTS

func TestListCodecsByType(t *testing.T) {

	cases := []schema.CodecType{
		schema.CodecType(ff.AVMEDIA_TYPE_AUDIO),
		schema.CodecType(ff.AVMEDIA_TYPE_VIDEO),
		schema.CodecType(ff.AVMEDIA_TYPE_SUBTITLE),
	}

	for _, codecType := range cases {
		t.Run(codecType.String(), func(t *testing.T) {
			require := require.New(t)

			resp := schema.ListCodecs(schema.CodecListRequest{Type: types.Ptr(codecType)})
			require.NotEmpty(resp)
			for _, codec := range resp {
				require.Equal(codecType, codec.Type)
				require.NotEmpty(codec.Name)
			}
		})
	}
}

func TestListCodecsNoFilterReturnsAllTypes(t *testing.T) {
	require := require.New(t)

	resp := schema.ListCodecs(schema.CodecListRequest{})

	seen := make(map[schema.CodecType]bool)
	for _, codec := range resp {
		seen[codec.Type] = true
	}
	require.True(seen[schema.CodecType(ff.AVMEDIA_TYPE_AUDIO)], "expected at least one audio codec")
	require.True(seen[schema.CodecType(ff.AVMEDIA_TYPE_VIDEO)], "expected at least one video codec")
	require.True(seen[schema.CodecType(ff.AVMEDIA_TYPE_SUBTITLE)], "expected at least one subtitle codec")
}

func TestListCodecsNoFilterReturnsEncodersAndDecoders(t *testing.T) {
	require := require.New(t)

	resp := schema.ListCodecs(schema.CodecListRequest{})

	var sawEncoder, sawDecoder bool
	for _, codec := range resp {
		if codec.IsEncoder {
			sawEncoder = true
		}
		if codec.IsDecoder {
			sawDecoder = true
		}
	}
	require.True(sawEncoder, "expected at least one encoder when IsEncoder is unset")
	require.True(sawDecoder, "expected at least one decoder when IsEncoder is unset")
}

func TestListCodecsFilterIsEncoder(t *testing.T) {
	require := require.New(t)

	encoders := schema.ListCodecs(schema.CodecListRequest{IsEncoder: types.Ptr(true)})
	require.NotEmpty(encoders)
	for _, codec := range encoders {
		require.True(codec.IsEncoder)
	}

	decoders := schema.ListCodecs(schema.CodecListRequest{IsEncoder: types.Ptr(false)})
	require.NotEmpty(decoders)
	for _, codec := range decoders {
		require.True(codec.IsDecoder)
	}
}

func TestListCodecsFilterIsDecoder(t *testing.T) {
	require := require.New(t)

	decoders := schema.ListCodecs(schema.CodecListRequest{IsDecoder: types.Ptr(true)})
	require.NotEmpty(decoders)
	for _, codec := range decoders {
		require.True(codec.IsDecoder)
	}

	nonDecoders := schema.ListCodecs(schema.CodecListRequest{IsDecoder: types.Ptr(false)})
	require.NotEmpty(nonDecoders)
	for _, codec := range nonDecoders {
		require.False(codec.IsDecoder)
	}
}

func TestListCodecsFilterIsEncoderAndIsDecoderCombined(t *testing.T) {
	require := require.New(t)

	// A single ffmpeg codec entry is always exactly one direction, so
	// requiring both simultaneously should never match anything.
	resp := schema.ListCodecs(schema.CodecListRequest{IsEncoder: types.Ptr(true), IsDecoder: types.Ptr(true)})
	require.Empty(resp)
}

func TestListCodecsFilterIsHardware(t *testing.T) {
	require := require.New(t)

	full := schema.ListCodecs(schema.CodecListRequest{})

	hardware := schema.ListCodecs(schema.CodecListRequest{IsHardware: types.Ptr(true)})
	for _, codec := range hardware {
		require.True(codec.IsHardware)
	}

	software := schema.ListCodecs(schema.CodecListRequest{IsHardware: types.Ptr(false)})
	for _, codec := range software {
		require.False(codec.IsHardware)
	}

	// Whether or not this ffmpeg build registers any hardware codecs, the two
	// filters must partition the full result set exactly.
	require.Len(full, len(hardware)+len(software))
}

func TestGetCodecDefaultsToEncoderThenDecoder(t *testing.T) {
	require := require.New(t)

	// "aac" has both an encoder and a decoder registered; the unset default
	// should resolve the encoder for backwards compatibility.
	codec, err := schema.GetCodec("aac", schema.CodecGetRequest{})
	require.NoError(err)
	require.True(codec.IsEncoder)
}

func TestGetCodecIsEncoderFilter(t *testing.T) {
	require := require.New(t)

	decoder, err := schema.GetCodec("aac", schema.CodecGetRequest{IsEncoder: types.Ptr(false)})
	require.NoError(err)
	require.True(decoder.IsDecoder)
	require.False(decoder.IsEncoder)

	encoder, err := schema.GetCodec("aac", schema.CodecGetRequest{IsEncoder: types.Ptr(true)})
	require.NoError(err)
	require.True(encoder.IsEncoder)
}

func TestGetCodecDecoderOptsExcludeEncodeOnlyTemplate(t *testing.T) {
	require := require.New(t)

	// bitrate/sample_rate/sample_format/channel_layout are encode-time knobs
	// that don't apply to decoding — the bitstream dictates them, not the
	// caller — so a decoder's Opts should never include them.
	decoder, err := schema.GetCodec("aac", schema.CodecGetRequest{IsEncoder: types.Ptr(false)})
	require.NoError(err)
	require.True(decoder.IsDecoder)

	encodeOnly := map[string]bool{
		schema.OptionAudioBitrate:  true,
		schema.OptionSampleRate:    true,
		schema.OptionSampleFormat:  true,
		schema.OptionChannelLayout: true,
	}
	for _, opt := range decoder.Opts {
		require.False(encodeOnly[opt.Name], "decoder %q should not expose encode-only option %q", decoder.Name, opt.Name)
	}
}
