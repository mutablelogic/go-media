package graph_test

import (
	"path/filepath"
	"testing"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// colors are the space, range, primaries and transfer of a file's video
type colors [4]string

var (
	hd      = colors{"bt709", "tv", "bt709", "bt709"}
	hdr     = colors{"bt2020nc", "tv", "bt2020", "smpte2084"}
	unknown = colors{"unknown", "unknown", "unknown", "unknown"}
)

func readColors(t *testing.T, path string) colors {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	par := r.Streams()[0].Par()
	return colors{
		ff.AVUtil_color_space_name(par.ColorSpace()), ff.AVUtil_color_range_name(par.ColorRange()),
		ff.AVUtil_color_primaries_name(par.ColorPrimaries()), ff.AVUtil_color_transfer_name(par.ColorTransfer()),
	}
}

// runColors writes the video which a graph makes from files, for its sources
// "a", "b" and so on, and returns its path
func runColors(t *testing.T, text string, opts map[string]any, paths ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.mkv")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(videoProfile(t, "ffv1", opts)))
	require.NoError(t, err)
	for i, path := range paths {
		r, err := reader.Open(t.Context(), path)
		require.NoError(t, err)
		_, err = g.AddSource(string(rune('a'+i)), r)
		require.NoError(t, err)
	}
	require.NoError(t, g.Parse(text))
	require.NoError(t, g.Run(t.Context()))
	return path
}

func colorFile(t *testing.T, c colors) string {
	t.Helper()
	path := runColors(t, "testsrc2=size=64x48:rate=25:duration=0.2,format=yuv420p[out:0]", map[string]any{
		profile.OptionColorSpace: c[0], profile.OptionColorRange: c[1],
		profile.OptionColorPrimaries: c[2], profile.OptionColorTransfer: c[3],
	})
	require.Equal(t, c, readColors(t, path))
	return path
}

func Test_Run_Color(t *testing.T) {
	sdrPath, hdrPath := colorFile(t, hd), colorFile(t, hdr)
	for name, test := range map[string]struct {
		text string
		opts map[string]any
		want colors
	}{
		"to the target":      {"[a:v][out:0]", nil, hd},
		"high dynamic range": {"[b:v]scale=32:24[out:0]", nil, hdr},
		"the first input":    {"[b:v][a:v]overlay=format=yuv420p10[out:0]", nil, hdr},
		// FFmpeg converts the inputs of a filter to one color space
		"the second input's output":  {"[a:v][b:v]scale2ref[x][out:0];[x]nullsink", nil, hdr},
		"a second concatenated":      {"[a:v][b:v]concat=n=1:v=2[x][out:0];[x]nullsink", nil, colors{"bt709", "tv", "bt2020", "smpte2084"}},
		"a clean source":             {"[a:v][b:v]decimate=ppsrc=1[out:0]", nil, colors{"bt709", "tv", "bt2020", "smpte2084"}},
		"one of different inputs":    {"[a:v]format=yuv420p10[x];[x][b:v]streamselect=map=1[out:0]", nil, colors{"bt709", "tv", "unknown", "unknown"}},
		"stacked":                    {"[a:v]split[x][y];[x][y]hstack[out:0]", nil, hd},
		"through a split":            {"[b:v]split[x][y];[x]nullsink;[y]hflip[out:0]", nil, hdr},
		"a filter which may change":  {"[b:v]setparams=color_primaries=bt709[out:0]", nil, colors{"bt2020nc", "tv", "unknown", "unknown"}},
		"a filter which changes one": {"[b:v]setparams=colorspace=bt709[out:0]", nil, colors{"bt709", "tv", "bt2020", "smpte2084"}},
		"converted":                  {"[a:v][out:0]", map[string]any{profile.OptionColorSpace: "smpte170m", profile.OptionColorRange: "pc"}, colors{"smpte170m", "pc", "bt709", "bt709"}},
		"what the profile says":      {"[a:v][out:0]", map[string]any{profile.OptionColorPrimaries: "bt2020", profile.OptionColorTransfer: "unknown"}, colors{"bt709", "tv", "bt2020", "unknown"}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, readColors(t, runColors(t, test.text, test.opts, sdrPath, hdrPath)))
		})
	}

	// A filter with no input has none
	assert.Equal(t, unknown[2:], func() []string {
		c := readColors(t, runColors(t, "testsrc2=size=64x48:rate=25:duration=0.2[out:0]", nil))
		return c[2:]
	}())
}
