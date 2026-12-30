package graph_test

import (
	"path/filepath"
	"slices"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// parse returns the only filter node in text
func parse(t *testing.T, text string) schema.Node {
	t.Helper()
	g := schema.New()
	require.NoError(t, g.Parse(text), text)
	require.Len(t, g.Nodes, 1, text)
	return *g.Node(g.Nodes[0].Name)
}

func filterOption(t *testing.T, filter, name string) schema.FilterOption {
	t.Helper()
	f, err := graph.Filter(filter)
	require.NoError(t, err)
	opt := f.Option(name)
	require.NotNil(t, opt, "%s: %s", filter, name)
	return *opt
}

func pads(types ...schema.MediaType) []schema.MediaType {
	return types
}

func padTypes(pads []schema.FilterPad) []schema.MediaType {
	var result []schema.MediaType
	for _, pad := range pads {
		result = append(result, pad.Type)
	}
	return result
}

////////////////////////////////////////////////////////////////////////////////
// FILTERS

func Test_Filters(t *testing.T) {
	filters := graph.Filters()
	require.NotEmpty(t, filters)
	assert.True(t, slices.IsSortedFunc(filters, func(a, b schema.Filter) int {
		if a.Name < b.Name {
			return -1
		}
		return 1
	}))
	byName := make(map[string]schema.Filter)
	for _, f := range filters {
		assert.Empty(t, f.Options, f.Name)
		byName[f.Name] = f
	}

	scale := byName["scale"]
	assert.NotEmpty(t, scale.Description)
	assert.Equal(t, pads(schema.MediaVideo), padTypes(scale.Inputs))
	assert.Equal(t, pads(schema.MediaVideo), padTypes(scale.Outputs))

	split := byName["split"]
	assert.True(t, split.DynamicOutputs)
	assert.False(t, split.DynamicInputs)
	assert.Empty(t, split.Outputs)

	assert.True(t, byName["volume"].Timeline)
	assert.False(t, byName["split"].Timeline)
	assert.Equal(t, pads(schema.MediaAudio), padTypes(byName["volume"].Inputs))
	assert.Empty(t, byName["sine"].Inputs)
}

func Test_Filter_missing(t *testing.T) {
	_, err := graph.Filter("missing")
	assert.ErrorIs(t, err, gomedia.ErrNotFound)
	_, err = graph.Filter("")
	assert.ErrorIs(t, err, gomedia.ErrNotFound)
}

// Those which don't work with a version of FFmpeg are left out
func Test_Filter_broken(t *testing.T) {
	for name, works := range map[string]uint{"aselect": 11<<16 | 4<<8 | 102, "blackdetect_vulkan": 12 << 16} {
		listed := slices.ContainsFunc(graph.Filters(), func(f schema.Filter) bool { return f.Name == name })
		_, err := graph.Filter(name)
		if ff.AVFilter_version() < works {
			assert.ErrorIs(t, err, gomedia.ErrNotFound, name)
			assert.False(t, listed, name)
		} else if listed {
			assert.NoError(t, err, name)
		} else {
			assert.NotEqual(t, "aselect", name) // Every build has it
		}
	}
}

// Every default and every named value of every filter is one which can be set
func Test_Filter_values(t *testing.T) {
	for _, f := range graph.Filters() {
		filter, err := graph.Filter(f.Name)
		if !assert.NoError(t, err, f.Name) {
			continue
		}
		names := make(map[string]bool)
		for _, opt := range filter.Options {
			for _, name := range append([]string{opt.Name}, opt.Aliases...) {
				assert.False(t, names[name], "%s: %s is there twice", f.Name, name)
				names[name] = true
			}
			assert.NotContains(t, opt.Type, "unknown", "%s: %s", f.Name, opt.Name)
			var values []string
			if opt.Default != "" {
				values = append(values, opt.Default)
			}
			for _, value := range opt.Values {
				values = append(values, value.Name)
			}
			for _, value := range values {
				node := schema.NewFilter("node", f.Name, schema.Opt(opt.Name, value))
				assert.NoError(t, graph.CheckNode(node))
			}
		}
	}
}

func Test_Filter_options(t *testing.T) {
	// An alias is one option, which can be changed while running
	w := filterOption(t, "scale", "width")
	assert.Equal(t, "w", w.Name)
	assert.Equal(t, []string{"width"}, w.Aliases)
	assert.Equal(t, "string", w.Type)
	assert.True(t, w.Runtime)
	assert.Empty(t, w.Class)
	assert.Nil(t, w.Min)

	// Named values, and a default which is one of them
	eval := filterOption(t, "scale", "eval")
	assert.Equal(t, "init", eval.Default)
	assert.False(t, eval.Runtime)
	require.Len(t, eval.Values, 2)
	assert.Equal(t, "frame", eval.Values[1].Name)
	assert.NotEmpty(t, eval.Values[1].Help)

	// Options which share named values have those which are in their range
	has := func(opt schema.FilterOption, name string) bool {
		return slices.ContainsFunc(opt.Values, func(v schema.FilterValue) bool { return v.Name == name })
	}
	assert.True(t, has(filterOption(t, "scale", "in_color_matrix"), "auto"))
	assert.False(t, has(filterOption(t, "scale", "out_color_matrix"), "auto"))

	// A range
	inputs := filterOption(t, "amix", "inputs")
	require.NotNil(t, inputs.Min)
	require.NotNil(t, inputs.Max)
	assert.Equal(t, 1.0, *inputs.Min)
	assert.Equal(t, "2", inputs.Default)

	// Flags, one with a name and none
	assert.Equal(t, "bicubic", filterOption(t, "scale", "sws_flags").Default)
	assert.Equal(t, "0", filterOption(t, "aresample", "swr_flags").Default)

	// Options of what a filter uses, and of every filter
	assert.Equal(t, "SWResampler", filterOption(t, "aresample", "async").Class)
	assert.Equal(t, "AVFilter", filterOption(t, "aresample", "threads").Class)
	assert.Equal(t, "AVFilter", filterOption(t, "volume", "enable").Class)

	// A filter which can't be enabled hasn't the option
	split, err := graph.Filter("split")
	require.NoError(t, err)
	assert.Nil(t, split.Option("enable"))
}

////////////////////////////////////////////////////////////////////////////////
// NODES

func Test_ResolveOptions(t *testing.T) {
	for _, test := range []struct {
		text string
		want []schema.Option
	}{
		{"null", []schema.Option{}},
		{"scale=640:-2", []schema.Option{schema.Opt("w", "640"), schema.Opt("h", "-2")}},
		{"scale=640:height=-2", []schema.Option{schema.Opt("w", "640"), schema.Opt("h", "-2")}},
		{"scale=640:-2:bilinear:1", []schema.Option{schema.Opt("w", "640"), schema.Opt("h", "-2"), schema.Opt("flags", "bilinear"), schema.Opt("interl", "1")}},
		{"scale=width=1:w=2", []schema.Option{schema.Opt("w", "1"), schema.Opt("w", "2")}},
		{"aresample=48000:async=1", []schema.Option{schema.Opt("sample_rate", "48000"), schema.Opt("async", "1")}},
		{"volume=2:enable='gt(t,1)'", []schema.Option{schema.Opt("volume", "2"), schema.Opt("enable", "gt(t,1)")}},
	} {
		got, err := graph.ResolveOptions(parse(t, test.text))
		require.NoError(t, err, test.text)
		assert.Equal(t, test.want, got, test.text)
	}
}

func Test_NodeOptions(t *testing.T) {
	opts, err := graph.NodeOptions(parse(t, "scale=640:width=320:eval=nonsense"))
	require.NoError(t, err)
	get := func(name string) schema.NodeOption {
		i := slices.IndexFunc(opts, func(o schema.NodeOption) bool { return o.Is(name) })
		require.GreaterOrEqual(t, i, 0, name)
		return opts[i]
	}

	// The last value is the node's, and it isn't checked
	assert.Equal(t, "320", get("w").Value)
	assert.True(t, get("w").Set)
	assert.Equal(t, "nonsense", get("eval").Value)

	// The default
	assert.Equal(t, "disable", get("force_original_aspect_ratio").Value)
	assert.False(t, get("force_original_aspect_ratio").Set)

	_, err = graph.NodeOptions(parse(t, "scale=missing=1"))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
}

func Test_CheckNode(t *testing.T) {
	for _, text := range []string{"null", "scale=640:-2:eval=frame", "scale=sws_flags=lanczos+accurate_rnd", "fade=in:0:30", "atrim=start=1.5:end=10"} {
		assert.NoError(t, graph.CheckNode(parse(t, text)), text)
	}
	for _, test := range []struct{ text, want string }{
		{"scale=missing=1", `scale has no option "missing"`},
		{"scale=eval=never", `option "eval": invalid value "never"`},
		{"amix=inputs=0", `option "inputs": invalid value "0"`},
		{"null=1", "0 options which can be given by position"},
		{"split=2:3", "1 options which can be given by position"},
		{"split=enable=1", `split has no option "enable"`},
	} {
		err := graph.CheckNode(parse(t, test.text))
		assert.ErrorIs(t, err, gomedia.ErrBadParameter, test.text)
		assert.ErrorContains(t, err, test.want, test.text)
	}

	// Every error, rather than the first
	err := graph.CheckNode(parse(t, "scale=missing=1:eval=never:interl=x"))
	assert.ErrorContains(t, err, "missing")
	assert.ErrorContains(t, err, "never")
	assert.ErrorContains(t, err, "interl")

	// Not a filter, not one which is built in, not a node, and not text
	assert.ErrorIs(t, graph.CheckNode(schema.NewSource("cam")), gomedia.ErrBadParameter)
	assert.ErrorIs(t, graph.CheckNode(schema.NewFilter("a", "missing")), gomedia.ErrNotFound)
	assert.ErrorIs(t, graph.CheckNode(schema.Node{}), gomedia.ErrBadParameter)
	assert.ErrorIs(t, graph.CheckNode(schema.NewFilter("a", "scale", schema.Opt("w", "1\x002"))), gomedia.ErrBadParameter)
}

func Test_NodePads(t *testing.T) {
	video, audio := schema.MediaVideo, schema.MediaAudio
	for _, test := range []struct {
		text    string
		in, out []schema.MediaType
	}{
		{"scale=640:-2", pads(video), pads(video)},
		{"sine", nil, pads(audio)},
		{"split", pads(video), pads(video, video)},
		{"split=3", pads(video), pads(video, video, video)},
		{"asplit=outputs=1", pads(audio), pads(audio)},
		{"amix=inputs=4", pads(audio, audio, audio, audio), pads(audio)},
		{"overlay", pads(video, video), pads(video)},
		{"concat=n=2:v=1:a=2", pads(video, audio, audio, video, audio, audio), pads(video, audio, audio)},
		{"channelsplit=channel_layout=5.1", pads(audio), pads(audio, audio, audio, audio, audio, audio)},
	} {
		in, out, err := graph.NodePads(parse(t, test.text))
		require.NoError(t, err, test.text)
		assert.Equal(t, test.in, padTypes(in), test.text)
		assert.Equal(t, test.out, padTypes(out), test.text)
	}

	// An option which isn't valid, and a filter which can't be initialized
	_, _, err := graph.NodePads(parse(t, "split=0"))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	_, _, err = graph.NodePads(schema.NewFilter("a", "movie", schema.Opt("filename", filepath.Join(t.TempDir(), "missing.mp4"))))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
}
