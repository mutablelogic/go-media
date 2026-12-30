package graph_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

////////////////////////////////////////////////////////////////////////////////
// HELPERS

func open(t *testing.T, name string) *reader.Reader {
	t.Helper()
	r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", name))
	require.NoError(t, err)
	t.Cleanup(func() { r.Close() })
	return r
}

// create returns a writer with an audio stream, 1
func create(t *testing.T) *writer.Writer {
	t.Helper()
	audio, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	require.NoError(t, audio.Set(profile.OptionSampleRate, uint64(44100)))
	require.NoError(t, audio.Set(profile.OptionSampleFormat, "fltp"))
	require.NoError(t, audio.Set(profile.OptionChannelLayout, "stereo"))
	w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("matroska"), writer.WithProfile(1, audio))
	require.NoError(t, err)
	t.Cleanup(func() { w.Close() })
	return w
}

func discard(frame.Frame) error {
	return nil
}

// newGraph returns a graph with a source, "cam", of video and audio, and a
// target, "out", which takes any
func newGraph(t *testing.T) *graph.Graph {
	t.Helper()
	g := graph.New()
	t.Cleanup(func() { assert.NoError(t, g.Close()) })
	_, err := g.AddSource("cam", open(t, "sample.mp4"))
	require.NoError(t, err)
	_, err = g.AddFrameTarget("out", discard)
	require.NoError(t, err)
	return g
}

func pad(t *testing.T, s string) schema.Pad {
	t.Helper()
	p, err := schema.ParsePad(s)
	require.NoError(t, err)
	return p
}

func link(t *testing.T, g *graph.Graph, from, to string) error {
	t.Helper()
	return g.Link(pad(t, from), pad(t, to))
}

func links(g *graph.Graph) []string {
	var result []string
	for _, link := range g.Schema().Links {
		result = append(result, link.String())
	}
	return result
}

// streams returns the index of the sample's video and audio streams
func streams(t *testing.T, g *graph.Graph) (video, audio string) {
	t.Helper()
	_, outputs := g.Node("cam").Pads()
	require.Len(t, outputs, 2)
	for _, p := range outputs {
		if p.Type == schema.MediaVideo {
			assert.Equal(t, "v", p.Name)
			video = p.Pad.String()
		} else {
			assert.Equal(t, "a", p.Name)
			audio = p.Pad.String()
		}
	}
	return video, audio
}

////////////////////////////////////////////////////////////////////////////////
// NODES

func Test_Graph_nodes(t *testing.T) {
	g := newGraph(t)
	small, err := g.AddFilter("small", "scale", schema.Opt("", "640"), schema.Opt("", "-2"))
	require.NoError(t, err)
	assert.Equal(t, "small", small.Name())
	assert.Equal(t, schema.NodeFilter, small.Type())
	assert.Same(t, small, g.Node("small"))
	assert.Nil(t, g.Node("missing"))
	require.Len(t, g.Nodes(), 3)
	assert.Equal(t, "cam", g.Nodes()[0].Name())

	// What isn't valid isn't added
	for _, test := range []struct {
		name, filter string
		opts         []schema.Option
		err          error
	}{
		{"small", "scale", nil, gomedia.ErrBadParameter},
		{"cam", "scale", nil, gomedia.ErrBadParameter},
		{"a b", "scale", nil, gomedia.ErrBadParameter},
		{"a", "missing", nil, gomedia.ErrNotFound},
		{"a", "scale", []schema.Option{schema.Opt("missing", "1")}, gomedia.ErrBadParameter},
		{"a", "split", []schema.Option{schema.Opt("", "0")}, gomedia.ErrBadParameter},
	} {
		_, err := g.AddFilter(test.name, test.filter, test.opts...)
		assert.ErrorIs(t, err, test.err, "%+v", test)
	}
	assert.Len(t, g.Nodes(), 3)
}

func Test_Graph_source(t *testing.T) {
	g := newGraph(t)
	streams(t, g)

	// One of the streams
	_, all := g.Node("cam").Pads()
	index, _ := all[1].Pad.Index()
	one, err := g.AddSource("one", open(t, "sample.mp4"), graph.WithStreams(index))
	require.NoError(t, err)
	_, outputs := one.Pads()
	require.Len(t, outputs, 1)
	assert.Equal(t, schema.NewPad("one", index), outputs[0].Pad)

	// A file's cover isn't a stream
	mp3, err := g.AddSource("mp3", open(t, "sample_with_artwork.mp3"))
	require.NoError(t, err)
	_, outputs = mp3.Pads()
	require.Len(t, outputs, 1)
	assert.Equal(t, schema.MediaAudio, outputs[0].Type)

	// Not a stream, no streams, no reader, and one which is closed
	r := open(t, "sample.mp4")
	_, err = g.AddSource("a", r, graph.WithStreams(index, 99))
	assert.ErrorIs(t, err, gomedia.ErrNotFound)
	_, err = g.AddSource("a", r, graph.WithStreams())
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	_, err = g.AddSource("a", nil)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	assert.NotEmpty(t, r.Streams(), "the reader is closed after an error")
	require.NoError(t, r.Close())
	_, err = g.AddSource("a", r)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
}

func Test_Graph_target(t *testing.T) {
	g := newGraph(t)
	video, audio := streams(t, g)
	w := create(t)
	file, err := g.AddTarget("file", w)
	require.NoError(t, err)
	inputs, outputs := file.Pads()
	assert.Empty(t, outputs)
	require.Len(t, inputs, 1)
	assert.Equal(t, "file:1", inputs[0].Pad.String())
	assert.Equal(t, schema.MediaAudio, inputs[0].Type)

	assert.ErrorIs(t, link(t, g, audio, "file:0"), gomedia.ErrNotFound)
	assert.ErrorIs(t, link(t, g, video, "file:1"), gomedia.ErrBadParameter)
	assert.NoError(t, link(t, g, audio, "file:1"))

	// A writer is one target's, and a target has one
	_, err = g.AddTarget("again", w)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	_, err = g.AddTarget("a", nil)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	_, err = g.AddFrameTarget("a", nil)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)

	// A writer whose streams aren't known yet takes any
	unknown, err := g.AddTarget("unknown", new(writer.Writer))
	require.NoError(t, err)
	inputs, _ = unknown.Pads()
	assert.Empty(t, inputs)
	assert.NoError(t, link(t, g, video, "unknown:7"))
	assert.NoError(t, link(t, g, audio, "unknown:0"))
}

// The graph closes what it's given
func Test_Graph_close(t *testing.T) {
	g := graph.New()
	a, b := open(t, "sample.mp4"), open(t, "sample.mp4")
	_, err := g.AddSource("a", a)
	require.NoError(t, err)
	_, err = g.AddSource("again", a)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	_, err = g.AddSource("b", b)
	require.NoError(t, err)

	require.NoError(t, g.Remove("a"))
	assert.Empty(t, a.Streams())
	assert.NotEmpty(t, b.Streams())
	assert.ErrorIs(t, g.Remove("a"), gomedia.ErrNotFound)

	require.NoError(t, g.Close())
	assert.Empty(t, b.Streams())
	assert.Empty(t, g.Nodes())
	assert.NoError(t, g.Close())
}

////////////////////////////////////////////////////////////////////////////////
// LINKS

func Test_Graph_link(t *testing.T) {
	g := newGraph(t)
	video, audio := streams(t, g)
	_, err := g.AddFilter("small", "scale")
	require.NoError(t, err)

	// "v" is the stream's index, so it's the same link
	require.NoError(t, link(t, g, "cam:v", "small:0"))
	require.NoError(t, link(t, g, video, "small:0"))
	assert.Equal(t, []string{video + " -> small:0"}, links(g))

	for _, test := range []struct {
		from, to string
		err      error
	}{
		{"small:1", "out:0", gomedia.ErrNotFound},
		{"small:0", "missing:0", gomedia.ErrNotFound},
		{"missing:0", "out:0", gomedia.ErrNotFound},
		{"cam:9", "out:0", gomedia.ErrNotFound},
		{"cam:v", "small:1", gomedia.ErrNotFound},
		{"small:0", "small:0", gomedia.ErrBadParameter},
	} {
		assert.ErrorIs(t, link(t, g, test.from, test.to), test.err, "%+v", test)
	}
	assert.Len(t, links(g), 1)

	require.NoError(t, g.Unlink(pad(t, "cam:v"), pad(t, "small:0")))
	assert.Empty(t, links(g))
	assert.ErrorIs(t, g.Unlink(pad(t, "cam:v"), pad(t, "small:0")), gomedia.ErrNotFound)

	// Audio isn't video
	err = link(t, g, audio, "small:0")
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	assert.ErrorContains(t, err, "the output is audio, and the input is video")
	assert.Empty(t, links(g))

	// A source which has no video
	_, err = g.AddSource("mp3", open(t, "sample_with_artwork.mp3"))
	require.NoError(t, err)
	assert.ErrorIs(t, link(t, g, "mp3:v", "small:0"), gomedia.ErrNotFound)
}

////////////////////////////////////////////////////////////////////////////////
// OPTIONS

func Test_Node_Set(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]scale@small=640:-2[out:0]"))
	small := g.Node("small")

	// An option which was given by position, by its alias
	require.NoError(t, small.Set("width", "320"))
	assert.Equal(t, []schema.Option{schema.Opt("w", "320"), schema.Opt("h", "-2")}, small.Schema().Options)
	require.NoError(t, small.Set("eval", "frame"))
	require.NoError(t, small.Set("interl", "1"))
	require.NoError(t, small.Delete("interl"))
	require.NoError(t, small.Delete("interl"))
	assert.Equal(t, []schema.Option{schema.Opt("w", "320"), schema.Opt("h", "-2"), schema.Opt("eval", "frame")}, small.Schema().Options)

	// The graph has them
	text, err := g.Text()
	require.NoError(t, err)
	assert.Contains(t, text, "scale@small=w=320:h=-2:eval=frame")
	opts, err := small.Options()
	require.NoError(t, err)
	assert.Equal(t, "320", opts[0].Value)

	// What isn't valid changes nothing
	assert.ErrorIs(t, small.Set("eval", "never"), gomedia.ErrBadParameter)
	assert.ErrorIs(t, small.Set("missing", "1"), gomedia.ErrBadParameter)
	assert.ErrorIs(t, small.Set("", "1"), gomedia.ErrBadParameter)
	assert.ErrorIs(t, small.Delete("missing"), gomedia.ErrBadParameter)
	assert.ErrorIs(t, g.Node("cam").Set("w", "1"), gomedia.ErrBadParameter)
	assert.Len(t, small.Schema().Options, 3)

	// A node which isn't in the graph, even when another has its name
	require.NoError(t, g.Remove("small"))
	assert.ErrorIs(t, small.Set("w", "1"), gomedia.ErrNotFound)
	_, err = g.AddFilter("small", "scale")
	require.NoError(t, err)
	assert.ErrorIs(t, small.Set("w", "1"), gomedia.ErrNotFound)
}

// Options which aren't valid alone
func Test_Node_SetOptions(t *testing.T) {
	g := newGraph(t)
	small, err := g.AddFilter("small", "scale")
	require.NoError(t, err)
	assert.ErrorIs(t, small.Set("w", "320"), gomedia.ErrBadParameter)
	require.NoError(t, small.SetOptions(schema.Opt("width", "320"), schema.Opt("height", "240")))
	want := []schema.Option{schema.Opt("w", "320"), schema.Opt("h", "240")}
	assert.Equal(t, want, small.Schema().Options)

	// All of them, or none
	assert.ErrorIs(t, small.SetOptions(schema.Opt("w", "640"), schema.Opt("eval", "never")), gomedia.ErrBadParameter)
	assert.ErrorIs(t, small.SetOptions(schema.Opt("w", "640"), schema.Opt("", "1")), gomedia.ErrBadParameter)
	assert.Equal(t, want, small.Schema().Options)
	assert.NoError(t, small.SetOptions())
}

// An option which changes the pads
func Test_Node_Set_pads(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]split@s=3[out:0][out:1][out:2]"))
	s := g.Node("s")
	require.NoError(t, s.Set("outputs", "4"))
	_, outputs := s.Pads()
	assert.Len(t, outputs, 4)

	// A pad which is linked would be lost
	assert.ErrorIs(t, s.Set("outputs", "2"), gomedia.ErrNotFound)
	assert.ErrorIs(t, s.Delete("outputs"), gomedia.ErrNotFound)
	_, outputs = s.Pads()
	assert.Len(t, outputs, 4)
	require.NoError(t, g.Unlink(pad(t, "s:2"), pad(t, "out:2")))
	assert.NoError(t, s.Set("outputs", "2"))
}

////////////////////////////////////////////////////////////////////////////////
// TEXT AND SCHEMA

func Test_Graph_Parse(t *testing.T) {
	for _, test := range []struct {
		text string
		want []string
	}{
		// Every pad is linked, as FFmpeg does
		{"split,hstack", []string{"split0:0 -> hstack0:0", "split0:1 -> hstack0:1"}},
		{"split=3,hstack=3", []string{"split0:0 -> hstack0:0", "split0:1 -> hstack0:1", "split0:2 -> hstack0:2"}},
		// Those which are left over, and those with a label, aren't
		{"split=3,hstack", []string{"split0:0 -> hstack0:0", "split0:1 -> hstack0:1"}},
		{"split[a],hstack", []string{"split0:1 -> hstack0:0"}},
		{"split,[a]hstack", []string{"split0:0 -> hstack0:1"}},
		{"split[a][b],scale", nil},
		{"scale,nullsink,testsrc,scale", []string{"scale0:0 -> nullsink0:0", "testsrc0:0 -> scale1:0"}},
		{"split[a][b];[b][a]hstack", []string{"split0:1 -> hstack0:0", "split0:0 -> hstack0:1"}},
	} {
		g := newGraph(t)
		require.NoError(t, g.Parse(test.text), test.text)
		assert.Equal(t, test.want, links(g), test.text)
	}

	// Sources and targets
	g := newGraph(t)
	video, audio := streams(t, g)
	require.NoError(t, g.Parse("[cam:v]scale@small=640:-2[out:0];[cam:a][out:1]"))
	assert.Equal(t, []string{video + " -> small:0", "small:0 -> out:0", audio + " -> out:1"}, links(g))
}

func Test_Graph_Parse_errors(t *testing.T) {
	g := newGraph(t)
	for _, test := range []struct {
		text string
		err  error
		want string
	}{
		{"null,missing", gomedia.ErrNotFound, `at 5`},
		{"null,scale=eval=never", gomedia.ErrBadParameter, `"never"`},
		{"[a][b]scale", gomedia.ErrBadParameter, "2 labels for 1 input pads"},
		{"scale[a][b]", gomedia.ErrBadParameter, "2 labels for 1 output pads"},
		{"scale,volume", gomedia.ErrBadParameter, "the output is video, and the input is audio"},
		{"[cam:a]scale", gomedia.ErrBadParameter, "the output is audio, and the input is video"},
		{"[cam:9]scale", gomedia.ErrNotFound, "cam:9"},
		{"[none:0]scale", gomedia.ErrNotFound, "none"},
	} {
		err := g.Parse(test.text)
		assert.ErrorIs(t, err, test.err, test.text)
		assert.ErrorContains(t, err, test.want, test.text)
	}
	assert.Len(t, g.Nodes(), 2)
	assert.Empty(t, links(g))
}

// A graph as JSON, or text, is the same graph with the same sources and targets
func Test_Graph_Import(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]split,hstack,scale@small=640:-2[out:0];[cam:a]volume=2[out:1]"))
	data, err := json.Marshal(g.Schema())
	require.NoError(t, err)
	text, err := g.Text()
	require.NoError(t, err)

	var stored schema.Graph
	require.NoError(t, json.Unmarshal(data, &stored))
	other := newGraph(t)
	require.NoError(t, other.Import(&stored))
	assert.Equal(t, g.Schema(), other.Schema())
	assert.NotNil(t, other.Node("small"))

	parsed := newGraph(t)
	require.NoError(t, parsed.Parse(text))
	assert.ElementsMatch(t, links(g), links(parsed))

	// The graph is changed without changing what it's from
	require.NoError(t, other.Node("small").Set("w", "320"))
	assert.Equal(t, "640", stored.Node("small").Options[0].Value)

	// Nothing is added when there's an error: the filters are there, a
	// source isn't, a target isn't one, and a link isn't valid
	assert.ErrorIs(t, other.Import(&stored), gomedia.ErrBadParameter)
	empty := graph.New()
	defer empty.Close()
	assert.ErrorIs(t, empty.Import(&stored), gomedia.ErrNotFound)
	_, err = empty.AddFrameTarget("cam", discard)
	require.NoError(t, err)
	err = empty.Import(&stored)
	assert.ErrorContains(t, err, "it's a target in the graph, not a source")
	assert.ErrorContains(t, err, "the graph has no target")
	assert.Len(t, empty.Nodes(), 1)
	assert.ErrorIs(t, empty.Import(nil), gomedia.ErrBadParameter)

	bad := newGraph(t)
	stored.Links = append(stored.Links, schema.Link{From: pad(t, "small:1"), To: pad(t, "out:2")})
	assert.ErrorIs(t, bad.Import(&stored), gomedia.ErrNotFound)
	assert.Len(t, bad.Nodes(), 2)
}

// Edits from more than one goroutine
func Test_Graph_concurrent(t *testing.T) {
	g := newGraph(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("small%d", i)
			assert.NoError(t, g.Parse(fmt.Sprintf("[cam:v]scale@%s=640:-2[out:%d]", name, i)))
			n := g.Node(name)
			assert.NoError(t, n.Set("w", "320"))
			_, err := n.Options()
			assert.NoError(t, err)
			n.Pads()
			_, err = g.Text()
			assert.NoError(t, err)
			if i%2 == 0 {
				assert.NoError(t, g.Remove(name))
			}
		}()
	}
	wg.Wait()
	assert.Len(t, g.Nodes(), 6)
	assert.Len(t, links(g), 8)
	assert.False(t, slices.Contains(g.Nodes(), nil))
}

// A source's "v" is its stream's index before links are compared, so the
// same link again does nothing, by either name
func Test_Graph_Parse_again(t *testing.T) {
	g := newGraph(t)
	video, _ := streams(t, g)
	require.NoError(t, g.Parse("[cam:v][out:0]"))
	require.NoError(t, g.Parse("[cam:v][out:0]"))
	require.NoError(t, g.Parse("["+video+"][out:0];[cam:v][out:0]"))
	assert.Len(t, links(g), 1)
	assert.ErrorIs(t, g.Parse("[cam:a][out:0]"), gomedia.ErrBadParameter)
}

// A chain links the pads which no label names, before it or after it
func Test_Graph_Parse_named_pads(t *testing.T) {
	for text, want := range map[string][]string{
		"split@s=3[h:1],hstack@h=3":     {"s:0->h:1", "s:1->h:0", "s:2->h:2"},
		"[s:1]null@n;split@s,hstack@h":  {"s:1->n:0", "s:0->h:0"},
		"split@s,hstack@h;[s:0]null@n":  {"s:1->h:0", "s:0->n:0"},
		"split@s,hstack@h;color@c[h:0]": {"s:0->h:1", "c:0->h:0"},
		"split@s,hstack@h":              {"s:0->h:0", "s:1->h:1"},
	} {
		g := graph.New()
		require.NoError(t, g.Parse(text), text)
		var got []string
		for _, link := range g.Schema().Links {
			got = append(got, link.From.String()+"->"+link.To.String())
		}
		assert.Equal(t, want, got, text)
	}
}

// A pad without a name isn't a source's stream which has none
func Test_Graph_no_pad_name(t *testing.T) {
	g := newGraph(t)
	_, err := g.AddSource("many", many(t))
	require.NoError(t, err)
	assert.Error(t, g.Link(schema.Pad{Node: "many"}, pad(t, "out:0")))
	require.NoError(t, link(t, g, "many:1", "out:0"))
	assert.Error(t, g.Unlink(schema.Pad{Node: "many"}, pad(t, "out:0")))
	assert.Len(t, links(g), 1)
}

// many returns a reader with two audio streams
func many(t *testing.T) *reader.Reader {
	t.Helper()
	path := filepath.Join(t.TempDir(), "many.mka")
	var opts []writer.Opt
	for i := range 2 {
		audio, err := profile.NewAudioProfile("aac")
		require.NoError(t, err)
		require.NoError(t, audio.Set(profile.OptionSampleRate, uint64(44100)))
		require.NoError(t, audio.Set(profile.OptionSampleFormat, "fltp"))
		require.NoError(t, audio.Set(profile.OptionChannelLayout, "stereo"))
		opts = append(opts, writer.WithProfile(i, audio))
	}
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), opts...)
	require.NoError(t, err)
	for i := range 2 {
		f, err := frame.NewAudioFrame(i)
		require.NoError(t, err)
		require.NoError(t, f.FromFloat32(make([]float32, 4096), 44100, 2))
		require.NoError(t, w.Encode(f))
		require.NoError(t, f.Close())
	}
	require.NoError(t, w.Close())
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)

	// Before its directory is removed, which Windows doesn't do to an open file
	t.Cleanup(func() { r.Close() })
	return r
}

// Adding a reader which another goroutine's removing, which closes it
func Test_Graph_concurrent_owner(t *testing.T) {
	g := newGraph(t)
	for range 20 {
		r := open(t, "sample.mp4")
		_, err := g.AddSource("a", r)
		require.NoError(t, err)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); assert.NoError(t, g.Remove("a")) }()
		go func() {
			defer wg.Done()
			_, err := g.AddSource("b", r)
			assert.Error(t, err)
		}()
		wg.Wait()
	}
}
