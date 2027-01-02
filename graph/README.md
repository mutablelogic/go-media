# Graph

A graph passes frames from sources, through FFmpeg's filters, to targets. A source is a file,
URL or device, or a filter which makes its own frames. A target is a file or URL to write, or a
Go function.

```go
import (
	graph "github.com/mutablelogic/go-media/graph"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
)

func resize(ctx context.Context, from, to string) error {
	g := graph.New()
	defer g.Close()

	// The graph closes the reader and the writer, once they're added
	r, err := reader.Open(ctx, from)
	if err != nil {
		return err
	}
	if _, err := g.AddSource("in", r); err != nil {
		return errors.Join(err, r.Close())
	}
	w, err := writer.Create(ctx, to, profile.OutputWithName("mp4"))
	if err != nil {
		return err
	}
	if _, err := g.AddTarget("out", w); err != nil {
		return errors.Join(err, w.Close())
	}

	if err := g.Parse("[in:v]scale=640:-2[out:0];[in:a][out:1]"); err != nil {
		return err
	}
	return g.Run(ctx)
}
```

The [examples](../examples/README.md#graphs) are programs which scale, overlay, mix and join files,
and more.

## Nodes and Links

Each source, filter and target is a node, with a name. A link is from an output pad to an input
pad, which are written as `node:pad`:

| Node | Pads |
| --- | --- |
| Source | The index of a stream of its reader, or `v` or `a` for its [best](../reader/README.md#properties) video or audio stream |
| Filter | The index of an input or output |
| Target | The id of a stream of its writer, or for a function, any number, which is the frame's `Stream` |

A source's output can have more than one link. Every other pad which a filter or writer has needs
one, so end an output which isn't used with the `nullsink` or `anullsink` filter.

There are three ways to add filters and links:

- `Parse` reads text in [FFmpeg's syntax](https://ffmpeg.org/ffmpeg-filters.html#Filtergraph-description),
  whose labels can be `node:pad`. `scale@small=640:-2` is a filter with the name `small`
- `AddFilter` and `Link` add them one at a time. An option's value is as it is, so it's the way
  to add text which a person typed, which would need escaping in a graph's text
- `Import` adds those of a `schema.Graph`, which can be [stored as JSON](#storing-as-json).
  `Schema` returns a graph's own, and `Text` returns it as text

A graph can be edited until it runs. `Node` returns a node by name, to `Set` its options, and
`Unlink` and `Remove` remove links and nodes. An edit which isn't valid is an error, and leaves the
graph as it was.

`Filters` lists FFmpeg's filters, and `Filter` returns one with its options.

## Sources

- Each source starts at zero, unless `WithSharedClock` keeps the time between those which were
  recorded together
- `WithLive` is for a stream which can't wait: its oldest frames are left out when the graph is
  more than a second behind. A device is always live
- `reader.WithContinuous` is for a network stream whose sender may restart, so that its timestamps carry
  on from those before
- Video from a phone, or a photo, is turned upright, unless `WithoutRotation` is given
- A filter without inputs, such as `testsrc2` or `sine`, is a source without a reader

## Targets

When its writer has no streams, a target has those which are linked. Each has the format's default
codec, or the one given by `WithProfile`. What a profile doesn't set, such as the size, frame rate
and colors, is what the graph produces:

```go
video, err := profile.NewVideoProfile("libx264")
...
g.AddTarget("out", w, graph.WithProfile(video))
```

A profile which [chooses its encoder](../profile/README.md#hardware), such as `h264` with `auto`, has the first which
opens with what the graph produces. `Validate` has which one, and its device.

A target ends when all of its streams have. With `WithShortest`, it ends with the first of them, such
as the sound of a recording when its picture ends.

Frames are converted to a profile's pixel or sample format and its color space and range. They
aren't converted to its size, frame rate, sample rate or channels, so add a filter for those.

HDR10 metadata goes from the source to the target, through filters which don't make the video brighter,
such as `scale`, `crop`, `fps`, `fade` and `overlay`. It's left out after others, such as `tonemap`, `eq` and
`lut3d`, or when clips which are joined don't have the same. A profile can set it. Dolby Vision and HDR10+
metadata doesn't go to the target.

`AddFrameTarget` calls a function with each frame, which is only valid until it returns. Return
`io.EOF` to stop. What a filter such as `ebur128` or `cropdetect` measures is in the frame's
`Metadata`:

```go
g.AddFrameTarget("loudness", func(f frame.Frame) error {
	fmt.Println(f.(*frame.AudioFrame).Metadata()["lavfi.r128.I"])
	return nil
})
g.Parse("[in:a]ebur128=metadata=1[loudness:0]")
```

## Using a Device

With `WithHardware`, a graph can use the filters for a [device](../hardware/README.md), such as a GPU, and
decode and encode video there, without copying frames to memory:

```go
device, err := hardware.Default()
if err != nil {
	return err
}
defer device.Close() // After the graph

g := graph.New(graph.WithHardware(device))
defer g.Close()
...
video, err := profile.NewVideoProfile("h264")
...
video.Set(profile.OptionHardware, profile.HardwareAuto)
g.AddTarget("out", w, graph.WithProfile(video))
g.Parse("[in:v]scale_vaapi=w=1280:h=720[out:0]")
```

Each type of device has its own filters:

| Device | Filters end with |
| --- | --- |
| CUDA | `_cuda`, `_npp` |
| VAAPI | `_vaapi` |
| Quick Sync | `_qsv` |
| VideoToolbox | `_vt`, `_videotoolbox` |
| Vulkan | `_vulkan` |
| Direct3D | `_d3d11`, `_d3d12` |

- Frames are copied to the device, or to memory, where a filter needs them to be: `hwupload` and `hwdownload` are
  added. A copy takes time, so put filters for the device next to each other
- Filters which only change a frame's time, or choose frames, such as `fps`, `trim`, `setpts` and `split`, take them
  where they are. `select` takes them in memory when it uses `scene`
- `hwmap=derive_device=opencl` maps frames to another type of device, whose filters can follow it, and
  `hwmap=derive_device=vaapi:reverse=1` maps them back to the graph's, when the drivers can
- A source is decoded on the device when everything it's linked to takes its frames there, and the device has a
  decoder for its codec. Video which is turned upright is decoded in memory, unless `WithoutRotation` is given
- A target's writer uses the graph's device, unless it has its own
- `AddFrameTarget` has frames in memory
- A link's `Hardware` from `Validate` is the type of device its frames are on, or empty for memory

## Storing as JSON

`Schema` returns a graph's structure, which `encoding/json` writes and reads:

```go
data, err := json.MarshalIndent(g.Schema(), "", "  ")
```

```json
{
  "nodes": [
    {"name": "in", "type": "source"},
    {"name": "out", "type": "target"},
    {"name": "small", "type": "filter", "filter": "scale", "options": [{"value": "640"}, {"value": "-2"}]}
  ],
  "links": [
    {"from": "in:0", "to": "small:0"},
    {"from": "small:0", "to": "out:0"}
  ]
}
```

To use it again, add sources and targets with the same names to a new graph, then `Import` it:

```go
var stored schema.Graph // graph/schema
if err := json.Unmarshal(data, &stored); err != nil {
	return err
}
g := graph.New()
defer g.Close()
// AddSource "in" and AddTarget "out", as above
if err := g.Import(&stored); err != nil {
	return err
}
```

`Import` adds everything, or when there's an error, nothing.

The JSON has the filters with their options, the links, and the names of the sources and targets.
Store anything else beside it:

- The files, URLs or devices of the sources and targets
- The options of a source, such as `WithLive` or `WithStreams`
- A target's profiles, which are also written and read by `encoding/json`, as a
  `profile.VideoProfile` or `profile.AudioProfile`

`Schema` has the index of a source's stream, such as `in:0`, even when it was linked as `in:v`. For
JSON which is used with files whose streams are in another order, write `in:v` or `in:a`, which
`Import` also reads.

[graph-json](../examples/graph-json/main.go) runs a graph which is stored as JSON, with files given
on the command line.

## Validating

`Validate` checks a graph without running it, as `Run` does first. It returns the problems, each
with its node, or the format of each link's frames, and how each stream is encoded.

## Running

`Run` returns when the sources end, or every target has. A graph whose sources don't end, such as
devices, runs until its context is cancelled. The frames in it are then written, and the outputs are
complete, so cancelling is how to stop a recording. The error is `ctx.Err()` itself when nothing
else went wrong:

```go
if err := g.Run(ctx); err != ctx.Err() {
	return err
}
```

## Limits

- Options can't be changed while a graph runs
- Cancelling doesn't stop an output which is waiting to write, such as to a server which has stopped
  reading
- A photo, or video whose rotation is only in its frames, isn't turned upright when it's from an input
  which can't seek, such as a pipe
- The CPU does the work, unless the graph has a [device](#using-a-device)
- Which filters there are depends on how FFmpeg was built: `drawtext` needs FreeType, and `subtitles` needs libass, for example
