package ffmpeg_test

import (
	"testing"
	"unsafe"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const children = ff.AV_OPT_SEARCH_CHILDREN

func newFilterGraph(t *testing.T) *ff.AVFilterGraph {
	t.Helper()
	graph := ff.AVFilterGraph_alloc()
	require.NotNil(t, graph)
	t.Cleanup(func() { ff.AVFilterGraph_free(graph) })
	return graph
}

// allocFilter returns a filter which isn't initialized
func allocFilter(t *testing.T, graph *ff.AVFilterGraph, filter, name string) *ff.AVFilterContext {
	t.Helper()
	ctx := ff.AVFilterGraph_alloc_filter(graph, ff.AVFilter_get_by_name(filter), name)
	require.NotNil(t, ctx, filter)
	return ctx
}

// initFilter returns a filter which is initialized with options as text
func initFilter(t *testing.T, graph *ff.AVFilterGraph, filter, name, args string) *ff.AVFilterContext {
	t.Helper()
	ctx := allocFilter(t, graph, filter, name)
	require.NoError(t, ff.AVFilterContext_init_str(ctx, args), filter)
	return ctx
}

// link links the first pads of filters, in order
func link(t *testing.T, filters ...*ff.AVFilterContext) {
	t.Helper()
	for i := 1; i < len(filters); i++ {
		require.NoError(t, ff.AVFilterContext_link(filters[i-1], 0, filters[i], 0))
	}
}

func newFrame(t *testing.T) *ff.AVFrame {
	t.Helper()
	frame := ff.AVUtil_frame_alloc()
	require.NotNil(t, frame)
	t.Cleanup(func() { ff.AVUtil_frame_free(frame) })
	return frame
}

// videoFrame returns a 64x64 frame
func videoFrame(t *testing.T, pts int64) *ff.AVFrame {
	t.Helper()
	frame := newFrame(t)
	frame.SetWidth(64)
	frame.SetHeight(64)
	frame.SetPixFmt(ff.AV_PIX_FMT_YUV420P)
	frame.SetPts(pts)
	require.NoError(t, ff.AVUtil_frame_get_buffer(frame, false))
	return frame
}

const videoArgs = "video_size=64x64:pix_fmt=yuv420p:time_base=1/25"

////////////////////////////////////////////////////////////////////////////////
// BUILDING

func Test_avfilter_alloc_filter(t *testing.T) {
	graph := newFilterGraph(t)
	assert.Nil(t, ff.AVFilterGraph_alloc_filter(graph, nil, "none"))

	// Options are set as plain values, which aren't escaped
	ctx := allocFilter(t, graph, "metadata", "meta")
	value := `it's 10:30, [here]; \now`
	require.NoError(t, ff.AVUtil_opt_set(unsafe.Pointer(ctx), "mode", "add", children))
	require.NoError(t, ff.AVUtil_opt_set(unsafe.Pointer(ctx), "key", "title", children))
	require.NoError(t, ff.AVUtil_opt_set(unsafe.Pointer(ctx), "value", value, children))
	assert.Error(t, ff.AVUtil_opt_set(unsafe.Pointer(ctx), "missing", "1", children))
	require.NoError(t, ff.AVFilterContext_init_dict(ctx, nil))
	got, err := ff.AVUtil_opt_get(unsafe.Pointer(ctx), "value", children)
	require.NoError(t, err)
	assert.Equal(t, value, got)

	// The graph has the filter
	assert.Equal(t, ctx, ff.AVFilterGraph_get_filter(graph, "meta"))
	assert.Nil(t, ff.AVFilterGraph_get_filter(graph, "missing"))
}

func Test_avfilter_init(t *testing.T) {
	graph := newFilterGraph(t)

	// A dictionary is left with the options which the filter doesn't have
	dict := ff.AVUtil_dict_alloc()
	defer ff.AVUtil_dict_free(dict)
	require.NoError(t, ff.AVUtil_dict_set(dict, "w", "320", 0))
	require.NoError(t, ff.AVUtil_dict_set(dict, "h", "240", 0))
	require.NoError(t, ff.AVUtil_dict_set(dict, "missing", "1", 0))
	ctx := allocFilter(t, graph, "scale", "a")
	require.NoError(t, ff.AVFilterContext_init_dict(ctx, dict))
	assert.Equal(t, []string{"missing"}, ff.AVUtil_dict_keys(dict))
	w, err := ff.AVUtil_opt_get(unsafe.Pointer(ctx), "w", children)
	require.NoError(t, err)
	assert.Equal(t, "320", w)

	// As text, an option the filter doesn't have is an error
	assert.NoError(t, ff.AVFilterContext_init_str(allocFilter(t, graph, "scale", "b"), "640:-2"))
	assert.Error(t, ff.AVFilterContext_init_str(allocFilter(t, graph, "scale", "c"), "missing=1"))
}

func Test_avfilter_buffersrc_parameters_video(t *testing.T) {
	graph := newFilterGraph(t)
	params := ff.AVBufferSrc_parameters_alloc()
	require.NotNil(t, params)
	defer ff.AVBufferSrc_parameters_free(params)
	params.SetPixFmt(ff.AV_PIX_FMT_YUV420P)
	params.SetSize(64, 48)
	params.SetTimeBase(ff.AVUtil_rational(1, 50))
	params.SetFrameRate(ff.AVUtil_rational(50, 1))
	params.SetSampleAspectRatio(ff.AVUtil_rational(4, 3))
	src := allocFilter(t, graph, "buffer", "src")
	require.NoError(t, ff.AVBufferSrc_parameters_set(src, params))
	require.NoError(t, ff.AVFilterContext_init_dict(src, nil))

	// The sink only accepts a format the source doesn't have
	sink := allocFilter(t, graph, "buffersink", "sink")
	require.NoError(t, ff.AVUtil_opt_set_array_pixel_fmt(unsafe.Pointer(sink), "pixel_formats", []ff.AVPixelFormat{ff.AV_PIX_FMT_RGB24}, children))
	require.NoError(t, ff.AVFilterContext_init_dict(sink, nil))
	link(t, src, sink)
	require.NoError(t, ff.AVFilterGraph_config(graph))

	assert.Equal(t, ff.AVMEDIA_TYPE_VIDEO, ff.AVBufferSink_get_type(sink))
	assert.Equal(t, ff.AV_PIX_FMT_RGB24, ff.AVBufferSink_get_format(sink))
	assert.Equal(t, 64, ff.AVBufferSink_get_w(sink))
	assert.Equal(t, 48, ff.AVBufferSink_get_h(sink))
	assert.True(t, ff.AVUtil_rational_equal(ff.AVUtil_rational(1, 50), ff.AVBufferSink_get_time_base(sink)))
	assert.True(t, ff.AVUtil_rational_equal(ff.AVUtil_rational(50, 1), ff.AVBufferSink_get_frame_rate(sink)))
	assert.True(t, ff.AVUtil_rational_equal(ff.AVUtil_rational(4, 3), ff.AVBufferSink_get_sample_aspect_ratio(sink)))
}

func Test_avfilter_buffersrc_parameters_audio(t *testing.T) {
	var stereo, mono ff.AVChannelLayout
	require.NoError(t, ff.AVUtil_channel_layout_from_string(&stereo, "stereo"))
	require.NoError(t, ff.AVUtil_channel_layout_from_string(&mono, "mono"))

	graph := newFilterGraph(t)
	params := ff.AVBufferSrc_parameters_alloc()
	require.NotNil(t, params)
	defer ff.AVBufferSrc_parameters_free(params)
	params.SetSampleFormat(ff.AV_SAMPLE_FMT_S16)
	params.SetSampleRate(48000)
	params.SetTimeBase(ff.AVUtil_rational(1, 48000))
	require.NoError(t, params.SetChannelLayout(stereo))
	src := allocFilter(t, graph, "abuffer", "src")
	require.NoError(t, ff.AVBufferSrc_parameters_set(src, params))
	require.NoError(t, ff.AVFilterContext_init_dict(src, nil))

	// The sink's formats are all different from the source's
	sink := allocFilter(t, graph, "abuffersink", "sink")
	obj := unsafe.Pointer(sink)
	require.NoError(t, ff.AVUtil_opt_set_array_sample_fmt(obj, "sample_formats", []ff.AVSampleFormat{ff.AV_SAMPLE_FMT_FLTP}, children))
	require.NoError(t, ff.AVUtil_opt_set_array_int(obj, "samplerates", []int{16000}, children))
	require.NoError(t, ff.AVUtil_opt_set_array_channel_layout(obj, "channel_layouts", []ff.AVChannelLayout{mono}, children))
	require.NoError(t, ff.AVFilterContext_init_dict(sink, nil))
	link(t, src, sink)
	require.NoError(t, ff.AVFilterGraph_config(graph))

	assert.Equal(t, ff.AVMEDIA_TYPE_AUDIO, ff.AVBufferSink_get_type(sink))
	assert.Equal(t, ff.AV_SAMPLE_FMT_FLTP, ff.AVSampleFormat(ff.AVBufferSink_get_format(sink)))
	assert.Equal(t, 16000, ff.AVBufferSink_get_sample_rate(sink))
	layout := ff.AVBufferSink_get_ch_layout(sink)
	assert.True(t, ff.AVUtil_channel_layout_compare(&mono, &layout))
}

func Test_avutil_opt_set_array(t *testing.T) {
	sink := allocFilter(t, newFilterGraph(t), "abuffersink", "sink")
	obj := unsafe.Pointer(sink)
	rates := func() string {
		value, err := ff.AVUtil_opt_get(obj, "samplerates", children)
		require.NoError(t, err)
		return value
	}

	// Values replace those which are there, whether there are more or fewer
	for _, test := range []struct {
		values []int
		want   string
	}{
		{[]int{48000}, "48000"},
		{[]int{8000, 16000, 44100}, "8000,16000,44100"},
		{[]int{22050, 24000}, "22050,24000"},
	} {
		require.NoError(t, ff.AVUtil_opt_set_array_int(obj, "samplerates", test.values, children))
		assert.Equal(t, test.want, rates())
		size, err := ff.AVUtil_opt_get_array_size(obj, "samplerates", children)
		require.NoError(t, err)
		assert.EqualValues(t, len(test.values), size)
	}

	// A value which is out of range doesn't change the option
	assert.Error(t, ff.AVUtil_opt_set_array_int(obj, "samplerates", []int{1, -5}, children))
	assert.Equal(t, "22050,24000", rates())

	// No values empties it
	require.NoError(t, ff.AVUtil_opt_set_array_int(obj, "samplerates", nil, children))
	size, err := ff.AVUtil_opt_get_array_size(obj, "samplerates", children)
	require.NoError(t, err)
	assert.Zero(t, size)

	// Not an option, and not an array
	assert.Error(t, ff.AVUtil_opt_set_array_int(obj, "missing", []int{1}, children))
	assert.Error(t, ff.AVUtil_opt_set_array_int(obj, "threads", []int{1}, children))
}

////////////////////////////////////////////////////////////////////////////////
// INSPECTING

func Test_avfilter_pads(t *testing.T) {
	video, audio := ff.AVMEDIA_TYPE_VIDEO, ff.AVMEDIA_TYPE_AUDIO
	overlay := ff.AVFilter_get_by_name("overlay")
	assert.Equal(t, []ff.AVFilterPad{{Name: "main", Type: video}, {Name: "overlay", Type: video}}, overlay.InputPads())
	assert.Equal(t, []ff.AVFilterPad{{Name: "default", Type: video}}, overlay.OutputPads())
	assert.Empty(t, ff.AVFilter_get_by_name("sine").InputPads())

	// Pads which depend on options are the initialized filter's
	graph := newFilterGraph(t)
	types := func(pads []ff.AVFilterPad) []ff.AVMediaType {
		var result []ff.AVMediaType
		for _, pad := range pads {
			assert.NotEmpty(t, pad.Name)
			result = append(result, pad.Type)
		}
		return result
	}
	assert.True(t, ff.AVFilter_get_by_name("amix").Flags().Is(ff.AVFILTER_FLAG_DYNAMIC_INPUTS))
	assert.Empty(t, ff.AVFilter_get_by_name("amix").InputPads())
	assert.Equal(t, []ff.AVMediaType{audio, audio, audio}, types(initFilter(t, graph, "amix", "mix", "inputs=3").InputPads()))
	assert.True(t, ff.AVFilter_get_by_name("split").Flags().Is(ff.AVFILTER_FLAG_DYNAMIC_OUTPUTS))
	assert.Equal(t, []ff.AVMediaType{video, video, video}, types(initFilter(t, graph, "split", "split", "3").OutputPads()))
	concat := initFilter(t, graph, "concat", "concat", "n=2:v=1:a=1")
	assert.Equal(t, []ff.AVMediaType{video, audio, video, audio}, types(concat.InputPads()))
	assert.Equal(t, []ff.AVMediaType{video, audio}, types(concat.OutputPads()))
}

func Test_avfilter_options(t *testing.T) {
	option := func(filter, name string) *ff.AVOption {
		for _, opt := range ff.AVUtil_opt_list_from_class(ff.AVFilter_get_by_name(filter).PrivClass()) {
			if opt.Name() == name {
				return opt
			}
		}
		t.Fatalf("%s has no option %q", filter, name)
		return nil
	}

	// Whether an option can be changed while running
	assert.NotZero(t, option("scale", "w").Flags()&ff.AV_OPT_FLAG_RUNTIME_PARAM)
	assert.Zero(t, option("scale", "eval").Flags()&ff.AV_OPT_FLAG_RUNTIME_PARAM)

	// The values which an option takes by name
	var names []string
	class := ff.AVFilter_get_by_name("scale").PrivClass()
	for _, opt := range ff.AVUtil_opt_list_consts_from_class(class, option("scale", "eval").Unit()) {
		names = append(names, opt.Name())
	}
	assert.Equal(t, []string{"init", "frame"}, names)
	assert.Empty(t, ff.AVUtil_opt_list_consts_from_class(class, option("scale", "w").Unit()))

	// Defaults, by how FFmpeg stores them
	assert.Equal(t, int64(-1), option("testsrc2", "duration").DefaultVal())
	assert.Equal(t, "25", option("testsrc2", "rate").DefaultVal())
	assert.Equal(t, "320x240", option("testsrc2", "size").DefaultVal())
	assert.Equal(t, ff.AVUtil_rational(1, 1), option("testsrc2", "sar").DefaultVal())
	assert.Nil(t, option("buffersink", "pixel_formats").DefaultVal())
	assert.Equal(t, "int_array", option("abuffersink", "samplerates").Type().String())
}

////////////////////////////////////////////////////////////////////////////////
// RUNNING

func Test_avfilter_command(t *testing.T) {
	graph := newFilterGraph(t)
	src := initFilter(t, graph, "buffer", "src", videoArgs)
	scale := initFilter(t, graph, "scale", "small", "32:32")
	sink := initFilter(t, graph, "buffersink", "sink", "")
	link(t, src, scale, sink)
	require.NoError(t, ff.AVFilterGraph_config(graph))

	// width is the width of the output for a frame
	width := func(pts int64) int {
		require.NoError(t, ff.AVBufferSrc_add_frame(src, videoFrame(t, pts)))
		frame := newFrame(t)
		require.NoError(t, ff.AVBufferSink_get_frame(sink, frame))
		return frame.Width()
	}
	assert.Equal(t, 32, width(0))

	// The filter's response
	response, err := ff.AVFilterGraph_send_command(graph, "small", "ping", "", ff.AVFILTER_CMD_FLAG_NONE)
	require.NoError(t, err)
	assert.Equal(t, "pong from:scale small\n", response)

	// A long response, from every filter
	response, err = ff.AVFilterGraph_send_command(graph, "all", "ping", "", ff.AVFILTER_CMD_FLAG_NONE)
	require.NoError(t, err)
	assert.Equal(t, "pong from:buffer src\npong from:scale small\npong from:buffersink sink\n", response)

	// An option which can be changed while running
	_, err = ff.AVFilterGraph_send_command(graph, "small", "w", "16", ff.AVFILTER_CMD_FLAG_ONE)
	require.NoError(t, err)
	assert.Equal(t, 16, width(1))

	// Not a command, not a value, and not a filter
	for _, test := range []struct {
		target, cmd, arg string
		nosys            bool
	}{{"small", "missing", "1", true}, {"small", "w", "(", false}, {"missing", "w", "1", true}} {
		var averr ff.AVError
		_, err = ff.AVFilterGraph_send_command(graph, test.target, test.cmd, test.arg, ff.AVFILTER_CMD_FLAG_NONE)
		require.ErrorAs(t, err, &averr, test)
		assert.Equal(t, test.nosys, averr.IsENOSYS(), test)
	}
	assert.Equal(t, 16, width(2))

	// A command which is queued for a frame's timestamp
	require.NoError(t, ff.AVFilterGraph_queue_command(graph, "small", "w", "48", ff.AVFILTER_CMD_FLAG_NONE, 1))
	assert.Equal(t, 16, width(24))
	assert.Equal(t, 48, width(25))
}

func Test_avfilter_request_oldest(t *testing.T) {
	graph := newFilterGraph(t)
	left := initFilter(t, graph, "buffer", "left", videoArgs)
	right := initFilter(t, graph, "buffer", "right", videoArgs)
	stack := initFilter(t, graph, "hstack", "stack", "")
	sink := initFilter(t, graph, "buffersink", "sink", "")
	link(t, left, stack, sink)
	require.NoError(t, ff.AVFilterContext_link(right, 0, stack, 1))
	require.NoError(t, ff.AVFilterGraph_config(graph))

	// Once one source has a frame, it's the other which is asked for one
	require.NoError(t, ff.AVBufferSrc_add_frame(left, videoFrame(t, 0)))
	var averr ff.AVError
	require.ErrorAs(t, ff.AVFilterGraph_request_oldest(graph), &averr)
	assert.True(t, averr.IsEAGAIN())
	assert.Zero(t, ff.AVBufferSrc_get_nb_failed_requests(left))
	assert.NotZero(t, ff.AVBufferSrc_get_nb_failed_requests(right))

	// There's no frame yet, and asking without a request doesn't ask the source
	frame := newFrame(t)
	failed := ff.AVBufferSrc_get_nb_failed_requests(right)
	assert.Error(t, ff.AVBufferSink_get_frame_flags(sink, frame, ff.AV_BUFFERSINK_FLAG_NO_REQUEST))
	assert.Equal(t, failed, ff.AVBufferSrc_get_nb_failed_requests(right))

	// With both, the sink has a frame, which is left there by a peek
	require.NoError(t, ff.AVBufferSrc_add_frame(right, videoFrame(t, 0)))
	assert.Zero(t, ff.AVBufferSrc_get_nb_failed_requests(right))
	require.NoError(t, ff.AVFilterGraph_request_oldest(graph))
	require.NoError(t, ff.AVBufferSink_get_frame_flags(sink, nil, ff.AV_BUFFERSINK_FLAG_PEEK))
	require.NoError(t, ff.AVBufferSink_get_frame_flags(sink, frame, ff.AV_BUFFERSINK_FLAG_NO_REQUEST))
	assert.Equal(t, 128, frame.Width())

	// Once the sources end, so does the sink
	require.NoError(t, ff.AVBufferSrc_close(left, 1, ff.AV_BUFFERSRC_FLAG_PUSH))
	require.NoError(t, ff.AVBufferSrc_close(right, 1, ff.AV_BUFFERSRC_FLAG_PUSH))
	assert.ErrorIs(t, ff.AVFilterGraph_request_oldest(graph), ff.AVError(ff.AVERROR_EOF))
}
