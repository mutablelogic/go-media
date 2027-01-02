#!/bin/sh
# packages.sh prints the Debian packages go-media's libraries need, for an
# FFmpeg license (gpl or lgpl, as the Makefile's FFMPEG_LICENSE): to build with
# them (dev), what building the libraries themselves needs as well (build), or
# to run what's linked with them (runtime).
#
#   apt install -y $(etc/docker/packages.sh dev gpl) $(etc/docker/packages.sh build gpl)
#
# The libraries are static, so only the libraries they link with are needed
# to run. An lgpl build only has decoders and libraries which FFmpeg allows
# in an LGPL build: libheif's HEVC and AV1 decoders, which FFmpeg also uses,
# the compression and XML libraries, OpenSSL, for HTTPS, what libass draws
# subtitles with, and what uses GPUs. A gpl build also has the encoders and
# other libraries FFmpeg is built with, including x264 and x265, which make it GPL.
set -e

usage() {
	echo "usage: $0 dev|build|runtime gpl|lgpl" >&2
	exit 2
}

[ $# -eq 2 ] || usage
case "$1" in
dev)
	# The tools to build the libraries, and the headers of what they link
	# with. OpenSSL links statically with zstd, so FFmpeg only finds it with
	# libzstd-dev. The types of files by their extensions, which a program
	# detects content types with, such as Go's mime package, are there too.
	# For GPUs, only VAAPI, which is for AMD and Intel, is linked with
	common="ca-certificates build-essential cmake nasm curl pkg-config \
		libde265-dev libaom-dev libdav1d-dev libxml2-dev liblzma-dev zlib1g-dev libssl-dev libzstd-dev \
		libfreetype-dev libfribidi-dev libharfbuzz-dev libfontconfig-dev libunibreak-dev \
		libva-dev libdrm-dev \
		media-types shared-mime-info"
	gpl="libmp3lame-dev libopus-dev libvorbis-dev libvpx-dev \
		libx264-dev libx265-dev libnuma-dev libzvbi-dev"
	;;
build)
	# NVIDIA's and Vulkan's headers, as FFmpeg loads their libraries when
	# they're used, and the compilers of CUDA's filters and Vulkan's shaders
	common="libffmpeg-nvenc-dev clang libvulkan-dev glslc"
	gpl=""
	;;
runtime)
	# The shared libraries which the static libraries link with, and the
	# types of files by their extensions, which a program detects content
	# types with, such as Go's mime package. Mesa's drivers are for AMD's GPUs, and
	# for Vulkan on Intel's, whose own is for VAAPI. Its free version can't encode
	# at a bitrate on some GPUs, so it's the one in Debian's non-free section,
	# which apt's sources need. NVIDIA's are the host's, and its Vulkan driver
	# needs libxext6 and libegl1
	common="ca-certificates libde265-0 libaom3 libdav1d7 libxml2 liblzma5 zlib1g \
		libssl3t64 libzstd1 libstdc++6 libgomp1 libfreetype6 libfribidi0 libharfbuzz0b \
		libfontconfig1 fonts-dejavu-core libunibreak6 libva2 libva-drm2 libdrm2 libvulkan1 \
		mesa-va-drivers mesa-vulkan-drivers libxext6 libegl1 media-types shared-mime-info"
	if [ "$(dpkg --print-architecture 2>/dev/null)" = amd64 ]; then
		common="$common intel-media-va-driver-non-free"
	fi
	gpl="libmp3lame0 libopus0 libvorbis0a libvorbisenc2 libvpx9 \
		libx264-164 libx265-215 libnuma1 libzvbi0"
	;;
*)
	usage
	;;
esac

case "$2" in
gpl) echo $common $gpl ;;
lgpl) echo $common ;;
*) usage ;;
esac
