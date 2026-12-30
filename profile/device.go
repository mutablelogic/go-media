package profile

import (
	"strings"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	types "github.com/mutablelogic/go-server/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

type DeviceListRequest struct {
	Name     *string `json:"name,omitempty" help:"Filter by device name." placeholder:"Built-in Microphone" example:"Built-in Microphone"`
	Format   *string `json:"format,omitempty" help:"Filter by device format name." placeholder:"avfoundation" example:"avfoundation"`
	IsInput  *bool   `json:"is_input,omitempty" help:"Filter by input capability." example:"true"`
	IsOutput *bool   `json:"is_output,omitempty" help:"Filter by output capability." example:"false"`
}

type DeviceList []Device

type Device struct {
	Format      string   `json:"format" help:"Device format (driver) name." example:"avfoundation"`
	Index       int      `json:"index" help:"Device index within its format." example:"0"`
	Name        string   `json:"name" help:"Device name." example:"Built-in Microphone"`
	Description string   `json:"description,omitempty" help:"Device description." example:"Built-in Microphone"`
	IsDefault   bool     `json:"is_default,omitempty" help:"Whether this is the default device for its format." example:"true"`
	IsInput     bool     `json:"is_input" help:"Whether this device can be used as an input." example:"true"`
	IsOutput    bool     `json:"is_output" help:"Whether this device can be used as an output." example:"false"`
	MediaTypes  []string `json:"media_types,omitempty" help:"Media types supported by this device." example:"[\"audio\"]"`
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func NewDevice(format string, isInput, isOutput bool, info *ff.AVDeviceInfo, index int, isDefault bool) *Device {
	if info == nil {
		return nil
	}

	mediaTypes := make([]string, 0, len(info.MediaTypes()))
	for _, mt := range info.MediaTypes() {
		mediaTypes = append(mediaTypes, CodecType(mt).String())
	}

	return &Device{
		Format:      format,
		Index:       index,
		Name:        info.Name(),
		Description: info.Description(),
		IsDefault:   isDefault,
		IsInput:     isInput,
		IsOutput:    isOutput,
		MediaTypes:  mediaTypes,
	}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (r Device) String() string {
	return types.Stringify(r)
}

func (r DeviceList) String() string {
	return types.Stringify(r)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

func (r Device) Kind() string {
	if r.IsInput && r.IsOutput {
		return "input/output"
	}
	if r.IsInput {
		return "input"
	}
	if r.IsOutput {
		return "output"
	}
	return ""
}

func (r Device) Media() string {
	return strings.Join(r.MediaTypes, ",")
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS - LIST

// ListDevices returns all devices available for the registered input/output
// audio/video device formats (e.g. avfoundation, alsa, pulse).
func ListDevices(req DeviceListRequest) DeviceList {
	result := make(DeviceList, 0, 16)

	matches := func(d *Device) bool {
		if req.Name != nil && d.Name != *req.Name {
			return false
		}
		if req.Format != nil && d.Format != *req.Format {
			return false
		}
		if req.IsInput != nil && d.IsInput != *req.IsInput {
			return false
		}
		if req.IsOutput != nil && d.IsOutput != *req.IsOutput {
			return false
		}
		return true
	}

	addInputDevices := func(format string, input *ff.AVInputFormat) {
		if input.Name() == "avfoundation" {
			// avfoundation multiplexes independently-indexed video and audio
			// devices through one demuxer, which the generic AVDeviceInfoList
			// shape can't represent - see AVFoundationListDevices for why.
			for _, av := range ff.AVFoundationListDevices(input) {
				d := &Device{
					Format:      format,
					Index:       av.Index,
					Name:        av.Name,
					Description: av.Name,
					IsDefault:   av.IsDefault,
					IsInput:     true,
					MediaTypes:  []string{CodecType(av.MediaType).String()},
				}
				if matches(d) {
					result = append(result, *d)
				}
			}
			return
		}

		list, err := ff.AVDevice_list_input_sources(input, "", nil)
		if err != nil || list == nil {
			return
		}
		defer ff.AVDevice_free_list_devices(list)
		for i, device := range list.Devices() {
			if d := NewDevice(format, true, false, device, i, list.Default() == i); d != nil && matches(d) {
				result = append(result, *d)
			}
		}
	}

	addOutputDevices := func(format string, output *ff.AVOutputFormat) {
		list, err := ff.AVDevice_list_output_sinks(output, "", nil)
		if err != nil || list == nil {
			return
		}
		defer ff.AVDevice_free_list_devices(list)
		for i, device := range list.Devices() {
			if d := NewDevice(format, false, true, device, i, list.Default() == i); d != nil && matches(d) {
				result = append(result, *d)
			}
		}
	}

	// Device formats are returned by separate audio/video iterators, but the
	// underlying driver (e.g. avfoundation) is the same one either way, so
	// dedupe by format name to avoid listing its devices twice.
	seenInput := make(map[string]bool)
	for d := ff.AVDevice_input_audio_device_first(); d != nil; d = ff.AVDevice_input_audio_device_next(d) {
		if name := d.Name(); !seenInput[name] {
			seenInput[name] = true
			addInputDevices(name, d)
		}
	}
	for d := ff.AVDevice_input_video_device_first(); d != nil; d = ff.AVDevice_input_video_device_next(d) {
		if name := d.Name(); !seenInput[name] {
			seenInput[name] = true
			addInputDevices(name, d)
		}
	}

	seenOutput := make(map[string]bool)
	for d := ff.AVDevice_output_audio_device_first(); d != nil; d = ff.AVDevice_output_audio_device_next(d) {
		if name := d.Name(); !seenOutput[name] {
			seenOutput[name] = true
			addOutputDevices(name, d)
		}
	}
	for d := ff.AVDevice_output_video_device_first(); d != nil; d = ff.AVDevice_output_video_device_next(d) {
		if name := d.Name(); !seenOutput[name] {
			seenOutput[name] = true
			addOutputDevices(name, d)
		}
	}

	return result
}
