package reader_test

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// times returns the times of the frames of a stream, up to a number of them, and whether
// there's a function for packets, so that no stream is skipped
func times(t *testing.T, r *reader.Reader, stream, most int, packets bool) (result []time.Duration) {
	t.Helper()
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		at, _ := f.(interface{ Time() (time.Duration, bool) }).Time()
		result = append(result, at)
		if len(result) == most {
			return io.EOF
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, decoder.Add(stream))
	var fn reader.PacketFn
	if packets {
		fn = func(*reader.Packet) error { return nil }
	}
	require.NoError(t, r.Decode(t.Context(), fn, decoder))
	return result
}

// Skipping other streams doesn't change what's read of one
func Test_Skip_same(t *testing.T) {
	for _, name := range []string{"sample.mp4", "streams.mkv", "programs.ts", "sample_with_artwork.mp4"} {
		skips, reads := openSkip(t, "../etc/test/"+name), openSkip(t, "../etc/test/"+name)
		for stream, p := range skips.Streams() {
			if p.Type() != profile.Video && p.Type() != profile.Audio {
				continue
			}
			var got [2][]time.Duration
			for i, r := range []*reader.Reader{reads, skips} {
				require.NoError(t, r.Seek(t.Context(), stream, r.StartTime(stream)))
				got[i] = times(t, r, stream, 0, r == reads)
			}
			assert.NotEmpty(t, got[0])
			assert.Equal(t, got[0], got[1], "%s stream %d", name, stream)
		}

		// They're all there for the next call
		require.NoError(t, skips.Seek(t.Context(), 0, skips.StartTime(0)))
		seen := map[int]bool{}
		require.NoError(t, skips.Decode(t.Context(), func(p *reader.Packet) error {
			seen[p.StreamIndex()] = true
			return nil
		}, nil))
		for stream := range skips.Streams() {
			assert.True(t, seen[stream], "%s stream %d", name, stream)
		}
	}
}

func openSkip(t *testing.T, url string, opt ...reader.Opt) *reader.Reader {
	t.Helper()
	r, err := reader.Open(t.Context(), url, opt...)
	require.NoError(t, err)
	t.Cleanup(func() { r.Close() })
	return r
}

// Only the quality which is decoded is downloaded
func Test_Skip_hls(t *testing.T) {
	const segments = 8
	var mu sync.Mutex
	asked := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dir, name := path.Split(r.URL.Path)
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		switch {
		case name == "master.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\na/list.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2000\nb/list.m3u8\n")
		case name == "list.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n")
			for i := range segments {
				fmt.Fprintf(w, "#EXT-X-DISCONTINUITY\n#EXTINF:1,\n%d.ts\n", i)
			}
			fmt.Fprint(w, "#EXT-X-ENDLIST\n")
		case strings.HasSuffix(name, ".ts"):
			mu.Lock()
			asked[dir]++
			mu.Unlock()
			w.Header().Set("Content-Type", "video/mp2t")
			http.ServeFile(w, r, "../etc/test/programs.ts")
		}
	}))
	defer server.Close()
	count := func(dir string) int {
		mu.Lock()
		defer mu.Unlock()
		return asked[dir]
	}

	r := openSkip(t, server.URL+"/master.m3u8")
	var qualities []int
	for stream, p := range r.Streams() {
		if p.Type() == profile.Video {
			qualities = append(qualities, stream)
		}
	}
	require.NotEmpty(t, qualities)
	first, last := min(qualities[0], qualities[len(qualities)-1]), 0
	for _, q := range qualities {
		first, last = min(first, q), max(last, q)
	}
	before := count("/b/")
	assert.NotEmpty(t, times(t, r, first, 0, false))
	assert.Equal(t, segments, count("/a/"))
	assert.Equal(t, before, count("/b/"), "the other quality is downloaded")

	// The other one is there afterwards
	require.NoError(t, r.Seek(t.Context(), last, r.StartTime(last)))
	a := count("/a/")
	assert.NotEmpty(t, times(t, r, last, 0, false))
	assert.LessOrEqual(t, count("/a/"), a+1)
	assert.Greater(t, count("/b/"), before)
}

// writeHLS writes two qualities and sound, each with its own playlist, and returns the
// playlist of all three. A live one has no end.
func writeHLS(t *testing.T, segment string, live bool) string {
	t.Helper()
	dir, seconds := t.TempDir(), 8
	if live {
		seconds = 24 // Enough for the streams to be found
	}
	for name, filter := range map[string]string{
		"a":     "testsrc2=d=%d:s=160x90:r=25,format=yuv420p[out:0]",
		"b":     "testsrc2=d=%d:s=320x180:r=25,format=yuv420p[out:0]",
		"sound": "sine=d=%d:r=48000[out:0]",
	} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, name), 0o755))
		output := profile.OutputWithName("hls")
		require.NoError(t, output.Set("hls_time", 2))
		require.NoError(t, output.Set("hls_list_size", 0))
		require.NoError(t, output.Set("hls_segment_type", segment))
		// FFmpeg only looks for "/" to put the fMP4 header next to the playlist
		playlist := filepath.ToSlash(filepath.Join(dir, name, "list.m3u8"))
		w, err := writer.Create(t.Context(), playlist, output)
		require.NoError(t, err)
		var opt graph.TargetOpt
		if name == "sound" {
			p, err := profile.NewAudioProfile("aac")
			require.NoError(t, err)
			opt = graph.WithProfile(p)
		} else {
			codec := "mpeg2video" // Which repeats its header, as each segment needs
			if segment == "fmp4" {
				codec = "mpeg4"
			}
			p, err := profile.NewVideoProfile(codec)
			require.NoError(t, err)
			require.NoError(t, p.Set(profile.OptionKeyframeInterval, 25))
			opt = graph.WithProfile(p)
		}
		g := graph.New()
		_, err = g.AddTarget("out", w, opt)
		require.NoError(t, err)
		require.NoError(t, g.Parse(fmt.Sprintf(filter, seconds)))
		require.NoError(t, g.Run(t.Context()))
		require.NoError(t, g.Close())
		if live {
			data, err := os.ReadFile(playlist)
			require.NoError(t, err)
			data = bytes.Replace(data, []byte("#EXT-X-ENDLIST"), nil, 1)
			data = bytes.Replace(data, []byte("#EXT-X-PLAYLIST-TYPE:VOD"), nil, 1)
			require.NoError(t, os.WriteFile(playlist, data, 0o644))
		}
	}
	master := filepath.Join(dir, "master.m3u8")
	require.NoError(t, os.WriteFile(master, []byte("#EXTM3U\n"+
		"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"s\",NAME=\"s\",DEFAULT=YES,URI=\"sound/list.m3u8\"\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=1000,AUDIO=\"s\"\na/list.m3u8\n"+
		"#EXT-X-STREAM-INF:BANDWIDTH=2000,AUDIO=\"s\"\nb/list.m3u8\n"), 0o644))
	return master
}

// remaining returns the packets of each stream which are left, by their times
func remaining(t *testing.T, r *reader.Reader) map[int][]time.Duration {
	t.Helper()
	result := map[int][]time.Duration{}
	require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
		at, known := r.PacketTime(p)
		assert.True(t, known)
		result[p.StreamIndex()] = append(result[p.StreamIndex()], at)
		return nil
	}, nil))
	return result
}

// Streams which were skipped are read from where the reader is, without a Seek, and
// nothing is read twice
func Test_Skip_resume(t *testing.T) {
	for _, segment := range []string{"mpegts", "fmp4"} {
		t.Run(segment, func(t *testing.T) {
			url := writeHLS(t, segment, false)
			all := remaining(t, openSkip(t, url))
			require.Len(t, all, 3)

			first := 0
			r, other := openSkip(t, url), openSkip(t, url)
			for r.Streams()[first].Type() != profile.Video {
				first++
			}
			want := times(t, other, first, 90, true)
			assert.Equal(t, want, times(t, r, first, 90, false))

			// The stream which was read goes on from its next packet
			left := remaining(t, r)
			require.Len(t, left, 3)
			assert.Equal(t, remaining(t, other)[first], left[first])
			at := all[first][len(all[first])-len(left[first])-1]
			assert.Greater(t, at, 3*time.Second)
			for stream, got := range left {
				require.LessOrEqual(t, len(got), len(all[stream]))
				assert.Equal(t, all[stream][len(all[stream])-len(got):], got, "stream %d", stream)
				assert.InDelta(t, at, got[0], float64(50*time.Millisecond), "stream %d", stream)
			}
		})
		t.Run(segment+" decoded", func(t *testing.T) {
			r := openSkip(t, writeHLS(t, segment, false))
			var streams []int
			for stream := range r.Streams() {
				streams = append(streams, stream)
			}
			slices.Sort(streams)
			for i, stream := range streams {
				got := times(t, r, stream, 25, false)
				require.Len(t, got, 25, "stream %d", stream)
				assert.GreaterOrEqual(t, got[0]-r.StartTime(stream), time.Duration(i)*300*time.Millisecond)
			}
		})
	}
}

// A live stream only goes back with later versions of FFmpeg, and otherwise it's an error
func Test_Skip_live(t *testing.T) {
	r := openSkip(t, writeHLS(t, "mpegts", true), reader.WithInput("", "live_start_index=0"))
	first, last := -1, -1
	for stream, p := range r.Streams() {
		if p.Type() == profile.Video && (first < 0 || stream < first) {
			first = stream
		}
		last = max(last, stream)
	}
	require.NotEqual(t, first, last)
	seen := times(t, r, first, 10, false)
	require.Len(t, seen, 10)
	var at time.Duration
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		at, _ = f.(interface{ Time() (time.Duration, bool) }).Time()
		return io.EOF
	})
	require.NoError(t, err)
	require.NoError(t, decoder.Add(last))
	if err := r.Decode(t.Context(), nil, decoder); err == nil {
		assert.Greater(t, at, seen[9])
	} else {
		assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
	}

	// What was read before goes on
	assert.Len(t, times(t, r, first, 10, false), 10)
}
