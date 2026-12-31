package graph_test

import (
	"maps"
	"path/filepath"
	"testing"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	types "github.com/mutablelogic/go-media/internal/types"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const (
	mastering = "G(8500,39850)B(6550,2300)R(35400,14600)WP(15635,16450)L(10000000,50)"
	light     = "1000,400"
)

var hdr10 = map[string]any{
	profile.OptionColorSpace:       "bt2020nc",
	profile.OptionColorRange:       "tv",
	profile.OptionColorPrimaries:   "bt2020",
	profile.OptionColorTransfer:    "smpte2084",
	profile.OptionChromaLocation:   "topleft",
	profile.OptionMasteringDisplay: mastering,
	profile.OptionContentLight:     light,
}

// runHDR writes the video which a graph makes from its sources "in" and
// "two", and returns its path
func runHDR(t *testing.T, codec, format, text string, opts map[string]any, sources ...string) string {
	t.Helper()
	p := videoProfile(t, codec, opts)
	path := filepath.Join(t.TempDir(), "out."+format)
	w, err := writer.Create(t.Context(), path, profile.OutputWithName(format))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(p))
	require.NoError(t, err)
	for i, source := range sources {
		r, err := reader.Open(t.Context(), source)
		require.NoError(t, err)
		_, err = g.AddSource([]string{"in", "two"}[i], r, graph.WithoutRotation())
		require.NoError(t, err)
	}
	require.NoError(t, g.Parse(text))
	require.NoError(t, g.Run(t.Context()))
	return path
}

// readHDR returns the chroma location, mastering display and content light level of a
// file's video
func readHDR(t *testing.T, path string) [3]string {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	c := r.Color(0)
	return [3]string{types.Value(c.ChromaLocation), types.Value(c.MasteringDisplay), types.Value(c.ContentLight)}
}

const hdrSource = "testsrc2=size=64x64:rate=25:duration=0.2,format=yuv420p10[out:0]"

// It's from the container, or for MPEG-TS, only in the video
func Test_Run_HDR(t *testing.T) {
	for _, codec := range []string{"libx265", "libx264"} {
		if _, err := profile.NewVideoProfile(codec); err != nil {
			continue
		}
		for _, format := range []string{"matroska", "mp4", "mpegts"} {
			t.Run(codec+" "+format, func(t *testing.T) {
				want := [3]string{"topleft", mastering, light}
				source := runHDR(t, codec, format, hdrSource, hdr10)
				require.Equal(t, want, readHDR(t, source))
				assert.Equal(t, want, readHDR(t, runHDR(t, codec, format, "[in:v]scale=32:32[out:0]", nil, source)))
			})
		}
	}
}

// It's left out when it may not be true of the target
func Test_Run_HDR_changed(t *testing.T) {
	source := runHDR(t, "ffv1", "matroska", hdrSource, hdr10)
	other := maps.Clone(hdr10)
	other[profile.OptionMasteringDisplay], other[profile.OptionContentLight] = "L(40000000,50)", "4000,900"
	two := runHDR(t, "ffv1", "matroska", hdrSource, other)
	for name, test := range map[string]struct {
		text string
		opts map[string]any
		want [3]string
	}{
		"kept":                       {"[in:v]scale=32:32,fps=5[out:0]", nil, [3]string{"topleft", mastering, light}},
		"stacked":                    {"[in:v]split[x][y];[x][y]hstack[out:0]", nil, [3]string{"topleft", mastering, light}},
		"another transfer":           {"[in:v]setparams=color_trc=bt709[out:0]", nil, [3]string{}},
		"the profile's transfer":     {"[in:v][out:0]", map[string]any{profile.OptionColorTransfer: "bt709"}, [3]string{"topleft", "", ""}},
		"another brightness":         {"[in:v]lutyuv=y=val/2[out:0]", nil, [3]string{"topleft", "", ""}},
		"a filter which isn't known": {"[in:v]colorlevels=romax=0.5[out:0]", nil, [3]string{"", "", ""}},
		"turned":                     {"[in:v]hflip[out:0]", nil, [3]string{"", mastering, light}},
		"joined to the same":         {"[in:v]split[x][y];[x][y]concat[out:0]", nil, [3]string{"topleft", mastering, light}},
		"joined to another":          {"[in:v][two:v]concat=n=2:v=1:a=0[out:0]", nil, [3]string{"topleft", "", ""}},
		"joined beside another":      {"[in:v][two:v][in:v][two:v]concat=n=2:v=2[out:0][x];[x]nullsink", nil, [3]string{"topleft", mastering, light}},
		"mixed with another":         {"[in:v][two:v]xfade=duration=0.1:offset=0.05[out:0]", nil, [3]string{"", "", ""}},
		"another chroma location":    {"[in:v]setparams=chroma_location=left[out:0]", nil, [3]string{"", mastering, light}},
		"no chroma to be anywhere":   {"[in:v]format=yuv444p10[out:0]", nil, [3]string{"", mastering, light}},
		"what the profile says":      {"[in:v][out:0]", map[string]any{profile.OptionContentLight: "500,100"}, [3]string{"topleft", mastering, "500,100"}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, readHDR(t, runHDR(t, "ffv1", "matroska", test.text, test.opts, source, two)))
		})
	}

	// A source may have it without saying what its transfer is
	source = runHDR(t, "ffv1", "matroska", hdrSource, map[string]any{profile.OptionMasteringDisplay: mastering})
	for transfer, want := range map[any]string{nil: mastering, "smpte2084": mastering, "bt709": ""} {
		opts := map[string]any{profile.OptionColorTransfer: transfer}
		assert.Equal(t, [3]string{"", want, ""}, readHDR(t, runHDR(t, "ffv1", "matroska", "[in:v]null[out:0]", opts, source)), transfer)
	}
}

// Turning video upright moves its chroma samples
func Test_Run_HDR_upright(t *testing.T) {
	for _, stored := range []bool{false, true} {
		r, err := reader.Open(t.Context(), samplePath("rotated.mp4"))
		require.NoError(t, err)
		require.Equal(t, "left", types.Value(r.Color(0).ChromaLocation))
		g := newGraph(t)
		var opts []graph.SourceOpt
		if stored {
			opts = append(opts, graph.WithoutRotation())
		}
		_, err = g.AddSource("in", r, opts...)
		require.NoError(t, err)
		addFile(t, g, "matroska", nil)
		require.NoError(t, g.Parse("[in:v][file:0]"))
		want := ""
		if stored {
			want = "left"
		}
		assert.Equal(t, want, profiles(t, g)["file:0"].Format.ChromaLocation)
	}
}
