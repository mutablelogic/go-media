// Package phototest makes photos for tests, which are stored in each of the ways an
// EXIF orientation has, and are all displayed the same.
package phototest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	// Packages
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// Width and Height are the size of a photo as it's displayed
const (
	Width  = 128
	Height = 64
)

// Orientations has what each EXIF orientation, from 1, is: whether it's mirrored left
// to right, and how it's then rotated clockwise, to be displayed
var Orientations = []struct {
	Mirrored bool
	Rotation int
}{{false, 0}, {true, 0}, {false, 180}, {true, 180}, {true, 270}, {false, 90}, {true, 90}, {false, 270}}

// corners are the colors of a photo's corners as it's displayed, by row
var corners = [2][2]color.RGBA{{{255, 0, 0, 255}, {0, 255, 0, 255}}, {{0, 0, 255, 255}, {255, 255, 255, 255}}}

// Image returns a photo's pixels as they're stored with an EXIF orientation
func Image(orientation int) *image.RGBA {
	w, h := Width, Height
	if orientation > 4 {
		w, h = h, w
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for row := range h {
		for column := range w {
			// Where the specification says that the row and column are displayed
			left, right := func(n int) int { return n }, func(n int) int { return Width - 1 - n }
			top, bottom := left, func(n int) int { return Height - 1 - n }
			x, y := 0, 0
			switch orientation {
			case 1:
				x, y = left(column), top(row)
			case 2:
				x, y = right(column), top(row)
			case 3:
				x, y = right(column), bottom(row)
			case 4:
				x, y = left(column), bottom(row)
			case 5:
				x, y = left(row), top(column)
			case 6:
				x, y = right(row), top(column)
			case 7:
				x, y = right(row), bottom(column)
			case 8:
				x, y = left(row), bottom(column)
			}
			img.SetRGBA(column, row, corners[y*2/Height][x*2/Width])
		}
	}
	return img
}

// JPEG returns a photo with an EXIF orientation, from 1 to 8
func JPEG(t *testing.T, orientation int) []byte {
	t.Helper()
	var data bytes.Buffer
	require.NoError(t, jpeg.Encode(&data, Image(orientation), &jpeg.Options{Quality: 95}))

	// An APP1 segment, with one tag, goes after the two bytes which start the file
	exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01")
	exif = append(exif, 0, byte(orientation), 0, 0, 0, 0, 0, 0)
	segment := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(exif)+2))
	return bytes.Join([][]byte{data.Bytes()[:2], segment, exif, data.Bytes()[2:]}, nil)
}

// Check checks that a photo, or its thumbnail, is as it's displayed
func Check(t *testing.T, img image.Image, msg ...any) {
	t.Helper()
	size := img.Bounds().Size()
	require.Equal(t, size.X, size.Y*Width/Height, msg...)
	for row := range 2 {
		for column := range 2 {
			want := corners[row][column]
			r, g, b, _ := img.At(img.Bounds().Min.X+size.X*(1+2*column)/4, img.Bounds().Min.Y+size.Y*(1+2*row)/4).RGBA()
			for i, c := range [][2]uint32{{uint32(want.R), r >> 8}, {uint32(want.G), g >> 8}, {uint32(want.B), b >> 8}} {
				assert.InDelta(t, c[0], c[1], 12, "row %d, column %d, color %d: %v", row, column, i, msg)
			}
		}
	}
}
