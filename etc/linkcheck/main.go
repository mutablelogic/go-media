// linkcheck is linked with each of the libraries, and prints their versions, and
// the GPUs and other devices which can be used.
// It's run where a program which uses them would be, such as in the runtime
// image, as it doesn't start when what they link with isn't there.
package main

import (
	"fmt"
	"os"

	// Packages
	hardware "github.com/mutablelogic/go-media/hardware"
	chromaprint "github.com/mutablelogic/go-media/sys/chromaprint"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	libass "github.com/mutablelogic/go-media/sys/libass"
	libexif "github.com/mutablelogic/go-media/sys/libexif"
	libfvad "github.com/mutablelogic/go-media/sys/libfvad"
	libheif "github.com/mutablelogic/go-media/sys/libheif"
	libraw "github.com/mutablelogic/go-media/sys/libraw"
)

func main() {
	version := func(v uint) string {
		return fmt.Sprintf("%d.%d.%d", v>>16, v>>8&0xFF, v&0xFF)
	}
	fmt.Println("libavcodec", version(ff.AVCodec_version()))
	fmt.Println("libavdevice", version(ff.AVDevice_version()))
	fmt.Println("libavfilter", version(ff.AVFilter_version()))
	fmt.Println("libavformat", version(ff.AVFormat_version()))
	fmt.Println("chromaprint", chromaprint.Version())
	fmt.Println("libheif", libheif.Libheif_get_version())
	fmt.Println("libraw", libraw.Libraw_version())

	major, minor, micro := libass.Ass_library_version()
	fmt.Printf("libass %d.%d.%d\n", major, minor, micro)

	// These don't have a version
	content := libexif.Exif_content_new()
	vad := libfvad.NewContext()
	if content == nil || vad == nil {
		fmt.Fprintln(os.Stderr, "libexif or libfvad can't allocate memory")
		os.Exit(1)
	}
	libexif.Exif_content_unref(content)
	vad.Free()
	fmt.Println("libexif, libfvad")

	// There may be none, or only a driver which uses the CPU, such as Mesa's llvmpipe
	for _, device := range hardware.Devices() {
		kind := "device"
		if device.Software {
			kind = "software"
		}
		fmt.Println(kind, device.Type, device.Device, device.Description)
	}
}
