// Package hdr converts HDR10 metadata to and from text, as x264 and x265 take it
package hdr

import (
	"fmt"
	"math"
	"regexp"
	"strconv"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	chromaUnits    = 50000 // In one
	luminanceUnits = 10000 // In a candela per square metre
)

var (
	reDisplay = regexp.MustCompile(`^(?:G\((\d+),(\d+)\)B\((\d+),(\d+)\)R\((\d+),(\d+)\)WP\((\d+),(\d+)\))?(?:L\((\d+),(\d+)\))?$`)
	reLight   = regexp.MustCompile(`^(\d+),(\d+)$`)
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// FormatMasteringDisplay returns "G(x,y)B(x,y)R(x,y)WP(x,y)L(max,min)", without what
// isn't known, or empty when nothing is
func FormatMasteringDisplay(m *ff.AVMasteringDisplayMetadata) string {
	if m == nil {
		return ""
	}
	var result string
	if rgb, white, ok := m.Primaries(); ok {
		pair := func(v [2]ff.AVRational) string {
			return fmt.Sprintf("(%d,%d)", units(v[0], chromaUnits), units(v[1], chromaUnits))
		}
		result = "G" + pair(rgb[1]) + "B" + pair(rgb[2]) + "R" + pair(rgb[0]) + "WP" + pair(white)
	}
	if least, most, ok := m.Luminance(); ok {
		result += fmt.Sprintf("L(%d,%d)", units(most, luminanceUnits), units(least, luminanceUnits))
	}
	return result
}

// ParseMasteringDisplay returns the metadata of FormatMasteringDisplay's text
func ParseMasteringDisplay(text string) (*ff.AVMasteringDisplayMetadata, error) {
	match := reDisplay.FindStringSubmatch(text)
	if match == nil || text == "" {
		return nil, gomedia.ErrBadParameter.Withf(`the mastering display is %q, not as "G(x,y)B(x,y)R(x,y)WP(x,y)L(max,min)"`, text)
	}
	var values [10]ff.AVRational
	for i, digits := range match[1:] {
		if digits == "" {
			continue
		}
		value, err := strconv.ParseInt(digits, 10, 32)
		if err != nil {
			return nil, gomedia.ErrBadParameter.Withf("the mastering display %q has a value which is too large", text)
		}
		den := chromaUnits
		if i >= 8 {
			den = luminanceUnits
		}
		values[i] = ff.AVUtil_rational(int(value), den)
	}
	m := new(ff.AVMasteringDisplayMetadata)
	if match[1] != "" {
		pair := func(i int) [2]ff.AVRational { return [2]ff.AVRational{values[i], values[i+1]} }
		m.SetPrimaries([3][2]ff.AVRational{pair(4), pair(0), pair(2)}, pair(6))
	}
	if match[9] != "" {
		m.SetLuminance(values[9], values[8])
	}
	return m, nil
}

// FormatContentLight returns the most light of a pixel, and of a frame on average, as
// "1000,400", or empty when it isn't known
func FormatContentLight(m *ff.AVContentLightMetadata) string {
	if m == nil {
		return ""
	}
	pixel, frame := m.Levels()
	return fmt.Sprintf("%d,%d", pixel, frame)
}

// ParseContentLight returns the metadata of FormatContentLight's text
func ParseContentLight(text string) (*ff.AVContentLightMetadata, error) {
	if match := reLight.FindStringSubmatch(text); match != nil {
		pixel, err1 := strconv.ParseUint(match[1], 10, 16)
		frame, err2 := strconv.ParseUint(match[2], 10, 16)
		if err1 == nil && err2 == nil {
			return ff.NewAVContentLightMetadata(uint(pixel), uint(frame)), nil
		}
	}
	return nil, gomedia.ErrBadParameter.Withf(`the content light level is %q, not as "1000,400"`, text)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// units returns how many units a value is, or zero for one which isn't valid
func units(v ff.AVRational, one float64) int64 {
	if v.Den() == 0 || v.Num() < 0 != (v.Den() < 0) {
		return 0
	}
	return int64(math.Round(min(ff.AVUtil_rational_q2d(v)*one, math.MaxInt32)))
}
