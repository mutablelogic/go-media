package writer_test

import (
	"path/filepath"
	"strings"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// An Ogg file's tags and artwork are the file's, as other formats' are, so they
// can be copied to and from one, replaced and removed
func TestOgg_Metadata(t *testing.T) {
	dir := t.TempDir()
	p, err := profile.NewAudioProfile("flac")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionSampleRate, 16000))
	require.NoError(t, p.Set(profile.OptionSampleFormat, "s16"))
	require.NoError(t, p.Set(profile.OptionChannelLayout, "mono"))
	path := filepath.Join(dir, "a.ogg")
	jpeg, png := testJPEG(t), testPNG(t)
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("ogg"), writer.WithProfile(0, p), writer.WithMetadata(
		gomedia.NewMetadata("title", "First"), gomedia.NewMetadata("artist", "Someone"), gomedia.NewMetadata(gomedia.MetaArtwork, jpeg),
	))
	require.NoError(t, err)
	f, err := frame.NewAudioFrame(0)
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, f.FromInt16(make([]int16, 16000), 16000, 1))
	require.NoError(t, w.Encode(f))
	require.NoError(t, w.Close())

	value := func(r *reader.Reader, key string) string {
		if tags := r.Metadata(key); len(tags) == 1 {
			return tags[0].Value()
		}
		return ""
	}
	r := open(t, path)
	require.Len(t, r.Streams(), 1)
	assert.Equal(t, "First", value(r, "title"))
	assert.Equal(t, "Someone", value(r, "artist"))
	require.Len(t, r.Metadata(gomedia.MetaArtwork), 1)
	assert.Equal(t, jpeg, r.Metadata(gomedia.MetaArtwork)[0].Bytes())
	for _, tag := range r.Streams()[0].(*profile.StreamProfile).Metadata() {
		assert.NotContains(t, []string{"title", "artist"}, tag.Key())
	}

	// A copy has the tags it's given, rather than the original's
	next := filepath.Join(dir, "b.ogg")
	require.NoError(t, copyTo(t, r, next, writer.WithMetadata(
		gomedia.NewMetadata("title", "Second"), gomedia.NewMetadata(gomedia.MetaArtwork, png),
	)))
	r = open(t, next)
	assert.Equal(t, "Second", value(r, "title"))
	assert.Empty(t, value(r, "artist"))
	require.Len(t, r.Metadata(gomedia.MetaArtwork), 1)
	assert.Equal(t, png, r.Metadata(gomedia.MetaArtwork)[0].Bytes())

	// With two streams, the second without packets, there's one of each
	source := next
	next = filepath.Join(dir, "two.ogg")
	first := r.Streams()[0]
	w, err = writer.Create(t.Context(), next, profile.OutputWithName("ogg"), writer.WithProfile(0, first), writer.WithProfile(5, p),
		writer.WithMetadata(gomedia.NewMetadata("title", "Two"), gomedia.NewMetadata(gomedia.MetaArtwork, png)))
	require.NoError(t, err)
	require.NoError(t, r.Decode(t.Context(), w.WritePacket, nil))
	require.NoError(t, w.Close())
	two := open(t, next)
	assert.Equal(t, "Two", value(two, "title"))
	assert.Len(t, two.Metadata(gomedia.MetaArtwork), 1)
	for _, stream := range two.Streams() {
		for _, tag := range stream.(*profile.StreamProfile).Metadata() {
			assert.NotEqual(t, "title", tag.Key())
		}
	}

	// To another format
	r = open(t, source)
	next = filepath.Join(dir, "c.flac")
	require.NoError(t, copyTo(t, r, next, writer.WithMetadata(r.Metadata()...), writer.WithMetadata(r.Metadata(gomedia.MetaArtwork)...)))
	r = open(t, next)
	assert.Equal(t, "Second", value(r, "title"))
	require.Len(t, r.Metadata(gomedia.MetaArtwork), 1)
	assert.Equal(t, png, r.Metadata(gomedia.MetaArtwork)[0].Bytes())

	// More than one artwork
	r = open(t, path)
	next = filepath.Join(dir, "d.ogg")
	require.NoError(t, copyTo(t, r, next, writer.WithMetadata(
		gomedia.NewMetadata(gomedia.MetaArtwork, png), gomedia.NewMetadata(gomedia.MetaArtwork, jpeg),
	)))
	if artwork := open(t, next).Metadata(gomedia.MetaArtwork); assert.Len(t, artwork, 2) {
		assert.Equal(t, png, artwork[0].Bytes())
		assert.Equal(t, jpeg, artwork[1].Bytes())
	}

	// Artwork which isn't an image
	assert.ErrorIs(t, copyTo(t, r, filepath.Join(dir, "d.ogg"), writer.WithMetadata(gomedia.NewMetadata(gomedia.MetaArtwork, []byte("x")))), gomedia.ErrBadParameter)
}

// The tags of a stream from another format, such as MKV, aren't in place of those
// the file is given
func TestOgg_StreamTags(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "a.mkv")
	p, err := profile.NewAudioProfile("flac")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionSampleRate, 16000))
	require.NoError(t, p.Set(profile.OptionSampleFormat, "s16"))
	require.NoError(t, p.Set(profile.OptionChannelLayout, "mono"))
	w, err := writer.Create(t.Context(), source, profile.OutputWithName("matroska"), writer.WithProfile(0, p), writer.WithProfile(1, p))
	require.NoError(t, err)
	for stream := range 2 {
		f, err := frame.NewAudioFrame(stream)
		require.NoError(t, err)
		require.NoError(t, f.FromInt16(make([]int16, 16000), 16000, 1))
		require.NoError(t, w.Encode(f))
		require.NoError(t, f.Close())
	}
	require.NoError(t, w.Close())

	// Give the streams titles
	input, err := ff.AVFormat_open_url(source, nil, nil)
	require.NoError(t, err)
	defer ff.AVFormat_close_input(input)
	require.NoError(t, ff.AVFormat_find_stream_info(input, nil))
	var opts []writer.Opt
	for i, title := range []string{"Speech", "Commentary"} {
		stream := input.Stream(i)
		tags := stream.Metadata()
		require.NotEmpty(t, ff.AVUtil_dict_keys(tags)) // ENCODER and DURATION
		require.NoError(t, ff.AVUtil_dict_set(tags, "title", title, ff.AV_DICT_NONE))
		stream.SetMetadata(tags)
		p, err := profile.NewStreamProfile(stream)
		require.NoError(t, err)
		opts = append(opts, writer.WithProfile(i, p))
	}

	for _, test := range []struct{ given, want string }{{"New", "New"}, {"", "Speech"}} {
		path := filepath.Join(dir, "b.ogg")
		w, err := writer.Create(t.Context(), path, profile.OutputWithName("ogg"), append(opts, writer.WithMetadata(gomedia.NewMetadata("TITLE", test.given)))...)
		require.NoError(t, err)
		require.NoError(t, open(t, source).Decode(t.Context(), w.WritePacket, nil))
		require.NoError(t, w.Close())

		r := open(t, path)
		got := make(map[string]string)
		for _, tag := range r.Metadata() {
			got[strings.ToLower(tag.Key())] = tag.Value()
		}
		assert.Equal(t, test.want, got["title"])
		assert.NotContains(t, got, "duration")
		assert.NotContains(t, got["encoder"], "flac")
		require.Len(t, r.Streams(), 2)
		var titles []string
		for _, tag := range r.Streams()[1].(*profile.StreamProfile).Metadata() {
			if strings.EqualFold(tag.Key(), "title") {
				titles = append(titles, tag.Value())
			}
		}
		assert.Equal(t, []string{"Commentary"}, titles)
	}
}
