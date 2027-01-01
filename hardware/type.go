package hardware

import (
	"cmp"
	"runtime"
	"slices"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Type is a way of using a device, such as CUDA or VAAPI. The same GPU may have
// more than one.
type Type ff.AVHWDeviceType

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	CUDA         = Type(ff.AV_HWDEVICE_TYPE_CUDA)         // NVIDIA, for NVDEC and NVENC too
	VAAPI        = Type(ff.AV_HWDEVICE_TYPE_VAAPI)        // Intel and AMD, on Linux
	QSV          = Type(ff.AV_HWDEVICE_TYPE_QSV)          // Intel Quick Sync Video
	Vulkan       = Type(ff.AV_HWDEVICE_TYPE_VULKAN)       // Most GPUs, on Linux and Windows
	VideoToolbox = Type(ff.AV_HWDEVICE_TYPE_VIDEOTOOLBOX) // macOS
	D3D11VA      = Type(ff.AV_HWDEVICE_TYPE_D3D11VA)      // Windows, with Direct3D 11
	D3D12VA      = Type(ff.AV_HWDEVICE_TYPE_D3D12VA)      // Windows, with Direct3D 12
	AMF          = Type(ff.AV_HWDEVICE_TYPE_AMF)          // AMD
)

// preferred returns the types which Default tries, in order
func preferred(goos string) []Type {
	switch goos {
	case "darwin":
		return []Type{VideoToolbox}
	case "windows":
		return []Type{CUDA, D3D12VA, D3D11VA, QSV, AMF, Vulkan}
	default:
		return []Type{CUDA, VAAPI, QSV, Vulkan}
	}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (t Type) String() string {
	return ff.AVHWDeviceType(t).String()
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// MarshalText returns the type's name, such as "cuda"
func (t Type) MarshalText() ([]byte, error) {
	return []byte(t.String()), nil
}

// UnmarshalText sets the type from its name, such as "cuda", whether or not FFmpeg
// is built with it
func (t *Type) UnmarshalText(data []byte) error {
	name := strings.ToLower(strings.TrimSpace(string(data)))
	typ := ff.AVUtil_hwdevice_find_type_by_name(name)
	if typ == ff.AV_HWDEVICE_TYPE_NONE {
		return gomedia.ErrBadParameter.Withf("invalid type of device: %q", name)
	}
	*t = Type(typ)
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS

// Types returns the types of device which FFmpeg is built with, those which Default
// tries first. There may be no device of a type here.
func Types() []Type {
	var result []Type
	for t := ff.AVUtil_hwdevice_iterate_types(ff.AV_HWDEVICE_TYPE_NONE); t != ff.AV_HWDEVICE_TYPE_NONE; t = ff.AVUtil_hwdevice_iterate_types(t) {
		result = append(result, Type(t))
	}
	order := preferred(runtime.GOOS)
	rank := func(t Type) int {
		if i := slices.Index(order, t); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(result, func(a, b Type) int { return cmp.Compare(rank(a), rank(b)) })
	return result
}
