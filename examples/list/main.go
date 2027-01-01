// list prints the codecs, formats, filters or devices which FFmpeg has, the hardware
// it can use, or the options of one codec, format or filter as JSON.
//
//	list codecs|formats|filters|devices|hardware
//	list codecs|formats|filters <name>
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
)

var errUsage = errors.New("usage: list codecs|formats|filters|devices|hardware [<name>]")

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	switch len(os.Args) {
	case 2:
		return list(os.Args[1])
	case 3:
		return get(os.Args[1], os.Args[2])
	default:
		return errUsage
	}
}

func list(kind string) error {
	switch kind {
	case "codecs":
		for _, c := range profile.ListCodecs(profile.CodecListRequest{}) {
			use := "decoder"
			if c.IsEncoder {
				use = "encoder"
			}
			fmt.Printf("%-20s %-8s %-8s %s\n", c.Name, c.Type, use, c.Description)
		}
	case "formats":
		for _, f := range profile.ListFormats(profile.FormatListRequest{}) {
			use := "read"
			if f.IsOutput {
				use = "write"
			}
			fmt.Printf("%-20s %-8s %s\n", f.Name, use, f.Description)
		}
	case "filters":
		for _, f := range graph.Filters() {
			fmt.Printf("%-20s %s\n", f.Name, f.Description)
		}
	case "devices":
		for _, d := range profile.ListDevices(profile.DeviceListRequest{}) {
			fmt.Printf("%-14s %d %v %s\n", d.Format, d.Index, d.MediaTypes, d.Description)
		}
	case "hardware":
		for _, info := range hardware.Devices() {
			if err := listHardware(info); err != nil {
				return err
			}
		}
	default:
		return errUsage
	}
	return nil
}

// listHardware prints a device, and the decoders and encoders which work with it
func listHardware(info hardware.Info) error {
	device, err := hardware.Open(info.Type, info.Device)
	if err != nil {
		return err
	}
	defer device.Close()
	name := strings.Join(strings.Fields(fmt.Sprint(info.Type, " ", info.Device, " ", info.Description)), " ")
	if info.Software {
		name += " (software)"
	}
	fmt.Println(name)
	for _, c := range device.Codecs() {
		use := "decoder"
		if c.Encoder {
			use = "encoder"
		}
		fmt.Printf("  %-20s %-8s %s\n", c.Name, use, strings.Join(c.Formats, " "))
	}
	return nil
}

func get(kind, name string) error {
	var result any
	var err error
	switch kind {
	case "codecs":
		result, err = profile.GetCodec(name, profile.CodecGetRequest{})
	case "formats":
		result, err = profile.GetFormat(name)
	case "filters":
		result, err = graph.Filter(name)
	default:
		return errUsage
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}
