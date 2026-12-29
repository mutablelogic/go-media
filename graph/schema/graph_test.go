package schema_test

import (
	"encoding/json"
	"testing"

	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func pad(t *testing.T, s string) schema.Pad {
	t.Helper()
	p, err := schema.ParsePad(s)
	require.NoError(t, err)
	return p
}

// newGraph returns a graph with a source "cam" and a target "out"
func newGraph(t *testing.T) *schema.Graph {
	t.Helper()
	g := schema.New()
	_, err := g.Add(schema.NewSource("cam"))
	require.NoError(t, err)
	_, err = g.Add(schema.NewTarget("out"))
	require.NoError(t, err)
	return g
}

func TestPad(t *testing.T) {
	p := pad(t, "cam:0")
	assert.Equal(t, schema.NewPad("cam", 0), p)
	index, ok := p.Index()
	assert.True(t, ok)
	assert.Equal(t, 0, index)

	_, ok = pad(t, "cam:v").Index()
	assert.False(t, ok)
	pad(t, "cam:a")

	for _, s := range []string{"cam", "cam:", ":0", "cam:x", "cam:-1", "1cam:0", "cam:0:1", "cam:00", "cam:01", "cam:99999999999999999999"} {
		_, err := schema.ParsePad(s)
		assert.Error(t, err, s)
	}

	// As JSON, it's "node:pad"
	data, err := json.Marshal(schema.Link{From: pad(t, "cam:0"), To: pad(t, "out:1")})
	require.NoError(t, err)
	assert.JSONEq(t, `{"from":"cam:0","to":"out:1"}`, string(data))
	var link schema.Link
	require.NoError(t, json.Unmarshal(data, &link))
	assert.Equal(t, "cam:0 -> out:1", link.String())
}

func TestNode(t *testing.T) {
	g := schema.New()
	n, err := g.Add(schema.NewFilter("small", "scale", schema.Opt("w", "640")))
	require.NoError(t, err)

	require.NoError(t, n.Set("h", "-2"))
	require.NoError(t, n.Set("w", "1280"))
	value, ok := n.Get("w")
	assert.True(t, ok)
	assert.Equal(t, "1280", value)
	assert.Equal(t, []schema.Option{schema.Opt("w", "1280"), schema.Opt("h", "-2")}, n.Options)
	assert.True(t, n.Delete("w"))
	assert.False(t, n.Delete("w"))
	assert.Error(t, n.Set("bad name", "1"))

	// Only a filter has options
	source, err := g.Add(schema.NewSource("cam"))
	require.NoError(t, err)
	assert.Error(t, source.Set("w", "640"))
	assert.NoError(t, g.Validate())

	// The graph's node is the one returned
	assert.Same(t, n, g.Node("small"))
	assert.Nil(t, g.Node("missing"))
}

func TestGraph_Add(t *testing.T) {
	g := newGraph(t)
	for _, node := range []schema.Node{
		schema.NewSource("cam"),                               // Its name is taken
		schema.NewSource(""),                                  // No name
		schema.NewSource("1cam"),                              // Not a name
		schema.NewFilter("f", ""),                             // No filter
		{Name: "f", Type: "other"},                            // Not a type
		{Name: "s", Type: schema.NodeSource, Filter: "scale"}, // A source has no filter
		schema.NewFilter("f", "scale", schema.Opt("w", "1"), schema.Option{Value: "2"}), // A value by position after a name
	} {
		_, err := g.Add(node)
		assert.Error(t, err, node.Name)
	}
	assert.Len(t, g.Nodes, 2)
}

func TestGraph_Link(t *testing.T) {
	g := newGraph(t)
	_, err := g.Add(schema.NewFilter("small", "scale"))
	require.NoError(t, err)
	_, err = g.Add(schema.NewFilter("big", "scale"))
	require.NoError(t, err)

	require.NoError(t, g.Link(pad(t, "cam:0"), pad(t, "small:0")))
	require.NoError(t, g.Link(pad(t, "cam:0"), pad(t, "small:0")), "the same link again does nothing")
	require.NoError(t, g.Link(pad(t, "cam:0"), pad(t, "big:0")), "a source's pad may have more than one link")
	require.NoError(t, g.Link(pad(t, "small:0"), pad(t, "out:0")))
	require.NoError(t, g.Link(pad(t, "cam:a"), pad(t, "out:1")))
	assert.Len(t, g.Links, 4)

	for _, link := range [][2]string{
		{"missing:0", "small:0"}, // No node
		{"small:0", "missing:0"},
		{"out:0", "big:0"},   // A target has no outputs
		{"big:0", "cam:0"},   // A source has no inputs
		{"small:v", "big:0"}, // A filter's pad is an index
		{"big:0", "out:v"},   // So is a target's
		{"big:0", "out:0"},   // out:0 is linked
		{"small:0", "big:1"}, // small:0 is linked
		{"big:0", "big:1"},   // A cycle
	} {
		assert.Error(t, g.Link(pad(t, link[0]), pad(t, link[1])), link)
	}

	require.NoError(t, g.Unlink(pad(t, "cam:0"), pad(t, "big:0")))
	assert.Error(t, g.Unlink(pad(t, "cam:0"), pad(t, "big:0")))
	assert.Len(t, g.Links, 3)

	// Removing a node removes its links
	require.NoError(t, g.Remove("small"))
	assert.Equal(t, []schema.Link{{From: pad(t, "cam:a"), To: pad(t, "out:1")}}, g.Links)
	assert.Error(t, g.Remove("small"))
	assert.NoError(t, g.Validate())
}

func TestGraph_Validate(t *testing.T) {
	// A graph read from JSON isn't checked as it's built
	var g schema.Graph
	require.NoError(t, json.Unmarshal([]byte(`{
		"nodes": [
			{"name": "cam", "type": "source"},
			{"name": "a", "type": "filter", "filter": "null"},
			{"name": "b", "type": "filter", "filter": "null"},
			{"name": "a", "type": "filter", "filter": "null"}
		],
		"links": [
			{"from": "cam:0", "to": "a:0"},
			{"from": "a:0", "to": "b:0"},
			{"from": "b:0", "to": "a:1"},
			{"from": "cam:0", "to": "a:0"}
		]
	}`), &g))
	err := g.Validate()
	require.Error(t, err)
	assert.ErrorContains(t, err, "a: more than one node has the name")
	assert.ErrorContains(t, err, "cam:0 -> a:0 is linked more than once")
	assert.ErrorContains(t, err, "its links make a cycle")
}

func TestGraph_Cycle(t *testing.T) {
	g := newGraph(t)
	for _, name := range []string{"a", "b"} {
		_, err := g.Add(schema.NewFilter(name, "null"))
		require.NoError(t, err)
	}
	require.NoError(t, g.Link(pad(t, "a:0"), pad(t, "b:0")))
	assert.ErrorContains(t, g.Link(pad(t, "b:0"), pad(t, "a:0")), "cycle")
	assert.Equal(t, []string{"a:0 -> b:0"}, links(g))
}

func TestGraph_Null(t *testing.T) {
	// A null node in JSON is an error, and doesn't panic
	var g schema.Graph
	require.NoError(t, json.Unmarshal([]byte(`{
		"nodes": [null],
		"links": [{"from": "a:0", "to": "b:0"}]
	}`), &g))
	assert.ErrorContains(t, g.Validate(), "a node is nil")
	assert.Nil(t, g.Node("a"))
	assert.Error(t, g.Remove("a"))
}

func TestGraph_PadIndex(t *testing.T) {
	// A filter's greatest index can be written as text, and one past it is an
	// error
	g := newGraph(t)
	_, err := g.Add(schema.NewFilter("m", "amix"))
	require.NoError(t, err)
	assert.Error(t, g.Link(pad(t, "cam:0"), schema.NewPad("m", 32768)))
	assert.Error(t, g.Link(schema.NewPad("m", 32768), pad(t, "out:0")))
	require.NoError(t, g.Link(pad(t, "cam:0"), schema.NewPad("m", 32767)))

	// A target's pads are its writer's stream ids, which may be greater
	require.NoError(t, g.Link(pad(t, "m:0"), pad(t, "out:65536")))
	require.NoError(t, g.Link(pad(t, "cam:1"), pad(t, "out:65537")))
	roundTrip(t, g)
}

func TestNode_Repeated(t *testing.T) {
	// When an option is given more than once, FFmpeg uses the last
	g := schema.New()
	require.NoError(t, g.Parse(`scale@s=1:w=320:h=240:w=640`))
	n := g.Node("s")
	value, _ := n.Get("w")
	assert.Equal(t, "640", value)
	require.NoError(t, n.Set("w", "1280"))
	value, _ = n.Get("w")
	assert.Equal(t, "1280", value)

	// Deleting it removes them all, but not options given by position
	assert.True(t, n.Delete("w"))
	assert.False(t, n.Delete(""))
	assert.Equal(t, []schema.Option{{Value: "1"}, schema.Opt("h", "240")}, n.Options)
}
