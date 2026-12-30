package media_test

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	// Packages
	media "github.com/mutablelogic/go-media"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func TestNewMetadata(t *testing.T) {
	title := media.NewMetadata("title", "A Title")
	assert.Equal(t, "title", title.Key())
	assert.Equal(t, "A Title", title.Value())
	assert.Equal(t, []byte("A Title"), title.Bytes())
	assert.Equal(t, "A Title", title.Any())
	assert.Nil(t, title.Image())
	assert.Equal(t, "7", media.NewMetadata("track", 7).Value())
	assert.Empty(t, media.NewMetadata("track", nil).Value())

	buf := new(bytes.Buffer)
	require.NoError(t, png.Encode(buf, image.NewGray(image.Rect(0, 0, 4, 2))))
	artwork := media.NewMetadata(media.MetaArtwork, buf.Bytes())
	assert.Equal(t, "image/png", artwork.Value())
	assert.Equal(t, buf.Bytes(), artwork.Bytes())
	require.NotNil(t, artwork.Image())
	assert.Equal(t, image.Pt(4, 2), artwork.Image().Bounds().Size())

	chapter := media.Chapter{Metadata: map[string]string{"title": "One"}}
	assert.Equal(t, "One", media.NewMetadata(media.MetaChapter, chapter).Value())
	assert.Equal(t, chapter, media.NewMetadata(media.MetaChapter, chapter).Any())
}
