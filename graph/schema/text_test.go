package schema_test

import (
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	schema "github.com/mutablelogic/go-media/graph/schema"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// links returns a graph's links as strings
func links(g *schema.Graph) []string {
	var result []string
	for _, link := range g.Links {
		result = append(result, link.String())
	}
	return result
}

// roundTrip checks that the graph's text is read back as the same graph
func roundTrip(t *testing.T, g *schema.Graph) {
	t.Helper()
	text, err := g.Text()
	require.NoError(t, err)
	other := newGraph(t)
	require.NoError(t, other.Parse(text), text)
	assert.Equal(t, g.Nodes, other.Nodes, text)
	assert.ElementsMatch(t, g.Links, other.Links, text)
}

func TestParse(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse(`[cam:0] scale@small=640:-2 , hflip [out:0];
		[cam:1]anull[out:1]`))

	// Filters are nodes, named with "@" or from the filter
	small := g.Node("small")
	require.NotNil(t, small)
	assert.Equal(t, schema.NewFilter("small", "scale", schema.Option{Value: "640"}, schema.Option{Value: "-2"}), *small)
	assert.Equal(t, "hflip", g.Node("hflip0").Filter)
	assert.Equal(t, "anull", g.Node("anull0").Filter)
	assert.Equal(t, []string{
		"cam:0 -> small:0",
		"small:0 -> hflip0:0",
		"hflip0:0 -> out:0",
		"cam:1 -> anull0:0",
		"anull0:0 -> out:1",
	}, links(g))
	roundTrip(t, g)
}

func TestParse_Labels(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse(`
		[cam:0]split@s[a][b];
		[a]scale@small=w=320:h=240[small];
		[b][small]overlay@pip=x=10:y=10[out:0]`))
	assert.Equal(t, []string{
		"cam:0 -> s:0",
		"s:0 -> small:0",
		"s:1 -> pip:0",
		"small:0 -> pip:1",
		"pip:0 -> out:0",
	}, links(g))
	roundTrip(t, g)

	// A later text links to the graph's filters by "node:pad"
	require.NoError(t, g.Unlink(pad(t, "pip:0"), pad(t, "out:0")))
	require.NoError(t, g.Parse(`[pip:0]hflip[out:0]`))
	assert.Contains(t, links(g), "pip:0 -> hflip0:0")
	assert.Contains(t, links(g), "hflip0:0 -> out:0")
	roundTrip(t, g)
}

func TestParse_Chain(t *testing.T) {
	// In a chain, labelled inputs come first, then the input linked in the
	// chain, and the output after the labelled ones is linked in the chain
	g := newGraph(t)
	require.NoError(t, g.Parse(`[cam:0]split@s[x],[cam:1]amix@m`))
	assert.Equal(t, []string{
		"cam:0 -> s:0",
		"cam:1 -> m:0",
		"s:1 -> m:1",
	}, links(g))

	// The output labelled "x" isn't linked, but keeps its index
	roundTrip(t, g)
}

func TestParse_Link(t *testing.T) {
	// Two labels on their own link a source to a target
	g := newGraph(t)
	require.NoError(t, g.Parse(`[cam:1][out:1]`))
	assert.Equal(t, []string{"cam:1 -> out:1"}, links(g))
	text, err := g.Text()
	require.NoError(t, err)
	assert.Equal(t, "[cam:1][out:1]", text)
}

func TestParse_Escaping(t *testing.T) {
	g := newGraph(t)
	// Escaped for the option's value, then again for the graph, as FFmpeg
	// reads it
	require.NoError(t, g.Parse(`[cam:0]drawtext@title=text=It\\\'s 10\\\:30\, here:x=10[out:0]`))
	value, _ := g.Node("title").Get("text")
	assert.Equal(t, "It's 10:30, here", value)

	// Values with characters which are special at either level are
	// escaped, and read back
	title := g.Node("title")
	for _, value := range []string{"a:b", "a,b;c[d]e", `back\slash`, "quote's", " padded ", "x=y"} {
		require.NoError(t, title.Set("text", value))
		roundTrip(t, g)
	}

	// A value given by its position, with "=", isn't read as a name
	pos := newGraph(t)
	_, err := pos.Add(schema.NewFilter("f", "drawtext", schema.Option{Value: "a=b"}))
	require.NoError(t, err)
	roundTrip(t, pos)
}

func TestParse_Errors(t *testing.T) {
	for _, text := range []string{
		`[cam:0]scale@cam`,     // The name is a node's
		`scale@a;scale@a`,      // More than once
		`[cam:0`,               // No "]"
		`[]scale`,              // Empty label
		`[cam:0]`,              // No filter
		`[cam:0][out:0],scale`, // A link in a chain
		`[missing:0]scale`,     // No node
		`[cam:0]scale[out:0];[cam:0]hflip[out:0]`, // out:0 linked twice
		`[a]scale;[a]hflip`,                       // A label on two inputs
		`scale[a];hflip[a]`,                       // A label on two outputs
		`scale=w=1:2`,                             // A value by position after a name
		`scale scale`,                             // Expected ";"
		`[cam:x]scale`,                            // Not a pad
		`[f:0]null@f`,                             // A cycle
		` sws_flags=bilinear;[cam:0]scale`,        // Options for the whole graph
	} {
		g := newGraph(t)
		assert.Error(t, g.Parse(text), text)

		// Nothing is added
		assert.Len(t, g.Nodes, 2, text)
		assert.Empty(t, g.Links, text)
	}
}

func TestParse_Unlinked(t *testing.T) {
	// A label only on an input leaves it unlinked, and keeps the index of
	// the input after it
	g := newGraph(t)
	require.NoError(t, g.Parse(`[x][cam:0]overlay@o[out:0]`))
	assert.Equal(t, []string{"cam:0 -> o:1", "o:0 -> out:0"}, links(g))
	roundTrip(t, g)
}

func TestParse_OptionSpace(t *testing.T) {
	// Whitespace around an option's name is left out, as in FFmpeg
	g := newGraph(t)
	require.NoError(t, g.Parse(`scale@s=w=320: h =240`))
	assert.Equal(t, []schema.Option{schema.Opt("w", "320"), schema.Opt("h", "240")}, g.Node("s").Options)
	roundTrip(t, g)
}

func TestParse_EmptyOption(t *testing.T) {
	// Empty values are kept, wherever they are
	for _, opts := range [][]schema.Option{
		{{Value: ""}},
		{{Value: "640"}, {Value: ""}},
		{{Value: ""}, {Value: "-2"}},
		{{Value: ""}, schema.Opt("h", "")},
	} {
		g := newGraph(t)
		_, err := g.Add(schema.NewFilter("s", "scale", opts...))
		require.NoError(t, err)
		roundTrip(t, g)
	}
}

func TestParse_Names(t *testing.T) {
	// A filter isn't given a name which the text gives to a later one
	g := newGraph(t)
	require.NoError(t, g.Parse(`[cam:0]scale=640:-2[x];[x]hflip@scale0[out:0]`))
	assert.Equal(t, "hflip", g.Node("scale0").Filter)
	assert.Equal(t, "scale", g.Node("scale1").Filter)
	roundTrip(t, g)
}

func TestParse_LabelReuse(t *testing.T) {
	// A label can be used again once it's linked two pads, whichever of
	// them comes first
	for _, text := range []string{
		`[cam:0]null@a[x];[x]null@b[x];[x]null@c[out:0]`,
		`[x]null@c[out:0];[cam:0]null@a[y];[y]null@b[x]`,
		`[x]null@b[y];[cam:0]null@a[x];[x]null@c[out:0];[y]null@d[x]`,
	} {
		g := newGraph(t)
		require.NoError(t, g.Parse(text), text)
		assert.Contains(t, links(g), "a:0 -> b:0", text)
		assert.Contains(t, links(g), "c:0 -> out:0", text)
		assert.Contains(t, links(g), map[bool]string{true: "d:0 -> c:0", false: "b:0 -> c:0"}[g.Node("d") != nil], text)
		roundTrip(t, g)
	}
}

// With how many pads each filter has, a chain links them all
func TestParseFunc(t *testing.T) {
	counts := map[string][2]int{"split": {1, 2}, "hstack": {2, 1}, "scale": {1, 1}, "nullsink": {1, 0}}
	pads := func(node schema.Node) (int, int, error) {
		n, ok := counts[node.Filter]
		if !ok {
			return 0, 0, gomedia.ErrNotFound.With(node.Filter)
		}
		return n[0], n[1], nil
	}
	for _, test := range []struct {
		text string
		want []string
	}{
		{"split,hstack", []string{"split0:0 -> hstack0:0", "split0:1 -> hstack0:1"}},
		{"split[a],[b]hstack", []string{"split0:1 -> hstack0:1"}},
		{"split,scale,hstack", []string{"split0:0 -> scale0:0", "scale0:0 -> hstack0:0"}},
		{"nullsink,scale", nil},
	} {
		g := schema.New()
		require.NoError(t, g.ParseFunc(test.text, pads, nil), test.text)
		assert.Equal(t, test.want, links(g), test.text)
	}

	g := schema.New()
	assert.ErrorIs(t, g.ParseFunc("scale,missing", pads, nil), gomedia.ErrNotFound)
	assert.ErrorIs(t, g.ParseFunc("[a][b]scale", pads, nil), gomedia.ErrBadParameter)
	assert.ErrorIs(t, g.ParseFunc("nullsink[a]", pads, nil), gomedia.ErrBadParameter)
	assert.ErrorIs(t, g.ParseFunc("scale,", pads, nil), gomedia.ErrBadParameter)
	assert.Empty(t, g.Nodes)
}
