package segmenter_test

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	// Packages
	segmenter "github.com/mutablelogic/go-media/segmenter"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// features are the stats which are written, and whose distribution is logged,
// to choose thresholds with
var features = []struct {
	name  string
	value func(segmenter.Stats) float64
}{
	{"speech", func(s segmenter.Stats) float64 { return s.Speech }},
	{"rms", func(s segmenter.Stats) float64 { return s.RMS }},
	{"peak", func(s segmenter.Stats) float64 { return s.Peak }},
	{"flatness", func(s segmenter.Stats) float64 { return s.Flatness }},
	{"zcr", func(s segmenter.Stats) float64 { return s.ZCR }},
	{"zcr_variation", func(s segmenter.Stats) float64 { return s.ZCRVariation }},
	{"low_energy", func(s segmenter.Stats) float64 { return s.LowEnergy }},
	{"modulation", func(s segmenter.Stats) float64 { return s.Modulation }},
	{"centroid", func(s segmenter.Stats) float64 { return s.Centroid }},
	{"flux", func(s segmenter.Stats) float64 { return s.Flux }},
	{"flux_variation", func(s segmenter.Stats) float64 { return s.FluxVariation }},
	{"rhythm", func(s segmenter.Stats) float64 { return s.Rhythm }},
	{"harmonicity", func(s segmenter.Stats) float64 { return s.Harmonicity }},
	{"voiced", func(s segmenter.Stats) float64 { return s.Voiced }},
}

// Test_Musan classifies the MUSAN corpus, in the folder MUSAN_DIR: up to
// MUSAN_LIMIT files of each kind, spread across it, or all of them when it's
// zero. The stats of each segment are written to MUSAN_CSV, if it's set.
func Test_Musan(t *testing.T) {
	dir := os.Getenv("MUSAN_DIR")
	if dir == "" {
		t.Skip("MUSAN_DIR isn't set")
	}
	limit, err := strconv.Atoi(cmp.Or(os.Getenv("MUSAN_LIMIT"), "50"))
	require.NoError(t, err)
	var out *csv.Writer
	if path := os.Getenv("MUSAN_CSV"); path != "" {
		f, err := os.Create(path)
		require.NoError(t, err)
		defer f.Close()
		out = csv.NewWriter(f)
		header := []string{"label", "path", "start", "duration", "class"}
		for _, f := range features {
			header = append(header, f.name)
		}
		require.NoError(t, out.Write(header))
	}

	// The least of each kind which is classified as it is. It's a little less
	// than for the whole corpus, as in the README
	for _, test := range []struct {
		label string
		class segmenter.Class
		least float64
	}{
		{"speech", segmenter.ClassSpeech, 0.75},
		{"music", segmenter.ClassMusic, 0.7},
		{"noise", segmenter.ClassOther, 0.35},
	} {
		segments := classify(t, filepath.Join(dir, test.label), limit, func(path string, s segmenter.Segment) {
			if out == nil {
				return
			}
			number := func(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }
			row := []string{test.label, path, number(s.Start.Seconds()), number(s.Duration.Seconds()), s.Class.String()}
			for _, f := range features {
				row = append(row, number(f.value(s.Stats)))
			}
			assert.NoError(t, out.Write(row))
		})

		var total time.Duration
		durations := make(map[segmenter.Class]time.Duration)
		for _, s := range segments {
			total += s.Duration
			durations[s.Class] += s.Duration
		}
		require.NotZero(t, total, test.label)
		text := fmt.Sprintf("%s: %.1f hours:", test.label, total.Hours())
		for _, class := range []segmenter.Class{segmenter.ClassSpeech, segmenter.ClassMusic, segmenter.ClassOther, segmenter.ClassSilence, segmenter.ClassUnknown} {
			text += fmt.Sprintf(" %v %.1f%%", class, 100*durations[class].Seconds()/total.Seconds())
		}
		t.Log(text)
		for _, f := range features {
			var values []float64
			for _, s := range segments {
				if s.Class != segmenter.ClassSilence {
					values = append(values, f.value(s.Stats))
				}
			}
			slices.Sort(values)
			if n := len(values); n > 0 {
				t.Logf("  %s p10 %.3f p50 %.3f p90 %.3f", f.name, values[n/10], values[n/2], values[n*9/10])
			}
		}
		assert.GreaterOrEqual(t, durations[test.class].Seconds()/total.Seconds(), test.least, test.label)
	}
	if out != nil {
		out.Flush()
		require.NoError(t, out.Error())
	}
}

// classify returns the segments of the WAV files in a folder, without their
// samples, and calls a function with each
func classify(t *testing.T, dir string, limit int, fn func(string, segmenter.Segment)) []segmenter.Segment {
	t.Helper()
	var files []string
	require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(path) == ".wav" {
			files = append(files, path)
		}
		return err
	}))
	if all := files; limit > 0 && len(all) > limit {
		files = make([]string, limit)
		for i := range files {
			files[i] = all[i*len(all)/limit]
		}
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	var result []segmenter.Segment
	ch := make(chan string)
	for range runtime.NumCPU() {
		wg.Go(func() {
			for path := range ch {
				seg, err := segmenter.Open(t.Context(), path, 16000,
					segmenter.WithSegments(2*time.Second),
					segmenter.WithMode(segmenter.ModeVADAggressive, 0, 0),
				)
				if !assert.NoError(t, err, path) {
					continue
				}
				assert.NoError(t, seg.Decode(t.Context(), func(s *segmenter.Segment) error {
					mu.Lock()
					defer mu.Unlock()
					segment := segmenter.Segment{Start: s.Start, Duration: s.Duration, Class: s.Class, Stats: s.Stats}
					result = append(result, segment)
					fn(path, segment)
					return nil
				}), path)
				assert.NoError(t, seg.Close(), path)
			}
		})
	}
	for _, path := range files {
		ch <- path
	}
	close(ch)
	wg.Wait()
	return result
}
