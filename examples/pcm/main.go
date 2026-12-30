// pcm decodes the first audio stream of a file to 16 kHz mono samples, which
// speech recognition takes, and writes them to standard output, as signed
// 16-bit little-endian integers.
//
//	pcm <file or URL> > audio.pcm
package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

func main() {
	ff.AVUtil_log_set_level(ff.AV_LOG_ERROR)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: pcm <file or URL> > audio.pcm")
	}
	r, err := reader.Open(os.Args[1])
	if err != nil {
		return err
	}
	defer r.Close()

	// The resampler converts frames of any format to the profile's
	p, err := profile.NewAudioProfile("pcm_s16le")
	if err != nil {
		return err
	}
	if err := errors.Join(
		p.Set(profile.OptionSampleFormat, "s16"),
		p.Set(profile.OptionSampleRate, 16000),
		p.Set(profile.OptionChannelLayout, "mono"),
	); err != nil {
		return err
	}
	resampler, err := writer.NewResampler(p.Par(), 0, ff.AVUtil_rational(1, 16000))
	if err != nil {
		return err
	}
	defer resampler.Close()

	out := bufio.NewWriter(os.Stdout)
	write := func(f frame.Frame) error {
		audio := f.(*frame.AudioFrame)
		return binary.Write(out, binary.LittleEndian, audio.Int16(0)[:audio.NumSamples()])
	}

	// Decode only the first audio stream
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		return resampler.Process(f, write)
	})
	if err != nil {
		return err
	}
	stream, err := firstAudio(r)
	if err != nil {
		return err
	}
	if err := decoder.Add(stream); err != nil {
		return err
	}
	if err := r.Decode(context.Background(), nil, decoder); err != nil {
		return err
	}

	// Write the samples which the resampler still has
	if err := resampler.Process(nil, write); err != nil {
		return err
	}
	return out.Flush()
}

// firstAudio returns the index of the first audio stream
func firstAudio(r *reader.Reader) (int, error) {
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		if streams[index].Type() == profile.CodecType(ff.AVMEDIA_TYPE_AUDIO) {
			return index, nil
		}
	}
	return 0, errors.New("there's no audio")
}
