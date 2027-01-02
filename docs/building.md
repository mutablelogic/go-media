# Building the Libraries

`make` builds FFmpeg, libass, Chromaprint, libexif, LibRaw, libheif and libfvad from source, for when
they can't be installed: see the [README](../README.md#using-it). Each release also has them built already, as
[images](#library-images) and [archives](#library-archives).

## Requirements

You'll need a C/C++ toolchain, `pkg-config`, `cmake` and `nasm`, plus the codec libraries you want support for -
FFmpeg's own configure step and libheif's CMake step both auto-detect optional codecs via
`pkg-config`, so anything not installed is simply compiled out rather than causing a build
failure. libass, which draws subtitles, needs FreeType, FriBidi and HarfBuzz, and fontconfig on Linux.
libplacebo, FFmpeg's GPU video rendering filter, is only
enabled with `make FFMPEG_LIBPLACEBO=1`, as the libplacebo which Debian trixie and Ubuntu 25.10
have doesn't build with FFmpeg 8. dav1d, the AV1 decoder, is only enabled from version 1.0.0,
which FFmpeg 8 needs, so an older one, such as Ubuntu 22.04's, is compiled out.

**macOS (Homebrew):**

```bash
# Basic dependencies (required)
brew install pkg-config cmake nasm curl freetype fribidi harfbuzz libunibreak lame opus libvorbis libvpx x264 x265 zvbi

# Recommended, for HEIF/AVIF decoding (libde265, aom, dav1d)
brew install libde265 aom dav1d jpeg

# Optional: homebrew-ffmpeg tap for more FFmpeg codecs
brew tap homebrew-ffmpeg/ffmpeg
brew install homebrew-ffmpeg/ffmpeg/ffmpeg \
  --with-fdk-aac --with-libbluray --with-libsoxr --with-libvidstab \
  --with-libvmaf --with-openh264 --with-openjpeg --with-rav1e \
  --with-srt --with-svt-av1 --with-webp --with-xvid --with-zimg
```

**Debian/Ubuntu:**

```bash
apt install pkg-config cmake nasm curl build-essential \
  libfreetype-dev libfribidi-dev libharfbuzz-dev libfontconfig-dev libunibreak-dev libmp3lame-dev libopus-dev libvorbis-dev libvpx-dev \
  libx264-dev libx265-dev libnuma-dev libzvbi-dev \
  libde265-dev libaom-dev aom-tools libdav1d-dev
```

On Ubuntu 26.04, `libaom-dev` needs `aom-tools` too, or libheif's configure stops at `AOM::aomdec`.

**Fedora:**

```bash
dnf install pkg-config cmake nasm curl freetype-devel fribidi-devel harfbuzz-devel \
  fontconfig-devel libunibreak-devel lame-devel opus-devel \
  libvorbis-devel libvpx-devel x264-devel x265-devel numactl-devel zvbi-devel \
  libde265-devel libaom-devel dav1d-devel
```

### Hardware Acceleration

FFmpeg is built with the hardware acceleration whose packages are found. `make` prints which it has, and which it
hasn't, after it configures FFmpeg. `make ffmpeg-hardware` prints them for the FFmpeg which is installed, and
`share/go-media/hardware.txt` in each dev image and archive has them.

| Acceleration | Debian/Ubuntu | Fedora | MSYS2 (`mingw-w64-ucrt-x86_64-...`) |
| --- | --- | --- | --- |
| NVIDIA (`nvenc`, `nvdec`) | `libffmpeg-nvenc-dev` | `nv-codec-headers` | `ffnvcodec-headers` |
| NVIDIA's CUDA filters (`cuda_llvm`) | and `clang` | and `clang` | and `clang` |
| AMD and Intel (`vaapi`) | `libva-dev libdrm-dev` | `libva-devel libdrm-devel` | |
| Intel (`libvpl`) | `libvpl-dev` | `libvpl-devel` | `libvpl` |
| Vulkan (`vulkan`) | `libvulkan-dev` | `vulkan-loader-devel` | `vulkan-headers vulkan-loader` |
| Vulkan's shaders (`spirv_compiler`) | and `glslc` | and `glslc` | and `shaderc` |
| AMD (`amf`) | | | `amf-headers` |

VideoToolbox on macOS, and Direct3D and Media Foundation on Windows, need no packages. FFmpeg 8.1 needs Vulkan 1.3.277
or later. An older one, such as Ubuntu 24.04's 1.3.275, is compiled out.

With Vulkan alone, FFmpeg decodes and encodes H.264, HEVC and AV1, and decodes VP9. ProRes, FFV1 and DPX, and the
`bwdif_vulkan` and `avgblur_vulkan` filters, need the shader compiler too. The other Vulkan filters, such as
`scale_vulkan`, aren't built: they need FFmpeg to be configured with `--enable-libshaderc` or `--enable-libglslang`.

A program which is built with VAAPI or `libvpl` needs their libraries to run, even without a GPU: `libva2 libva-drm2
libdrm2` for VAAPI on Debian. The others are loaded when they're used. Each also needs the GPU's driver, such as
`mesa-va-drivers` for VAAPI on AMD.

## Building

```bash
git clone https://github.com/mutablelogic/go-media
cd go-media
make
```

The static libraries and their pkg-config files are installed in `build/install`. `make ffmpeg` builds
FFmpeg, with libass, and there's a target for each of the others: `libass`, `chromaprint`, `libexif`, `libraw`, `libheif` and
`libfvad`. To build with them, in this module or your own:

```bash
export PKG_CONFIG_PATH="<go-media>/build/install/lib/pkgconfig"
export CGO_LDFLAGS_ALLOW="-(W|D|l:).*" CGO_LDFLAGS="-lstdc++"
go build ./...
```

Go's build cache doesn't notice when the libraries change, such as from Homebrew's FFmpeg to this one, so run
`go clean -cache` after changing them. `make`'s own targets do notice.

FFmpeg is built under the GPL by default. `make FFMPEG_LICENSE=lgpl` builds it under the LGPL, without x264
and x265: see [Licenses](licenses.md).

## Testing

```bash
make test             # Build all C deps and run the full Go test suite
make test-ffmpeg      # sys/<ffmpeg version>, reader, writer, frame, thumbnailer, graph
make test-chromaprint # sys/chromaprint
make test-exif        # sys/libexif
make test-raw         # sys/libraw
make test-heif        # sys/libheif
make test-libfvad     # sys/libfvad, segmenter
make test-libass      # sys/libass
make test-musan       # Classify the MUSAN corpus with the segmenter (downloads 11GB)
make test-profile     # the go-media package, profile/...
make test-examples    # Build the examples, and run those which need no hardware
make test-linkcheck   # Run a program which is linked with every library
```

`make test` leaves out `sys/sdl3` and `player`, which need SDL to be installed: run `go test ./sys/sdl3 ./player`. The
tests use neither the screen nor the speakers. `go build ./...` in this module needs SDL too.

## Single Binary

A program which is built with `make`'s libraries has FFmpeg and the others in it, but still loads the codecs and font
libraries from the system. For a program which needs nothing installed, build those as static libraries first, with
[vcpkg](https://github.com/microsoft/vcpkg). This is for every package except `player`, as SDL is left out.

The binary is about 80MB to 100MB, and is under the GPL v3 when it has x264 and x265. See [Licenses](licenses.md)
before distributing it.

**macOS:**

```bash
brew install pkg-config cmake nasm
git clone https://github.com/microsoft/vcpkg && ./vcpkg/bootstrap-vcpkg.sh
./vcpkg/vcpkg install --x-install-root="$PWD/static" --triplet arm64-osx \
  freetype fribidi "harfbuzz[core,freetype]" libunibreak openssl libxml2 \
  aom dav1d libde265 libvorbis libvpx mp3lame opus x264 "x265[multilib]"

# Only find vcpkg's libraries. LAME has no pkg-config file, so it's enabled by name
CODECS="$PWD/static/arm64-osx"
export PKG_CONFIG_LIBDIR="$CODECS/lib/pkgconfig"
export FFMPEG_CONFIG="--enable-libmp3lame --extra-cflags=-I$CODECS/include --extra-ldflags=-L$CODECS/lib"
git clone https://github.com/mutablelogic/go-media && make -C go-media BREW=

export PKG_CONFIG_PATH="$PWD/go-media/build/install/lib/pkgconfig"
export CGO_LDFLAGS_ALLOW="-(W|D|l:).*" CGO_LDFLAGS="-lstdc++"
cd <your module>
go clean -cache
go build -o app ./cmd/app
otool -L app    # Only lists /usr/lib and /System/Library
```

The program needs a macOS at least as new as the one it's built on.

**Linux:** build on Alpine, whose C library can be linked statically:

```dockerfile
FROM golang:1.27-alpine AS builder
RUN apk add --no-cache autoconf autoconf-archive automake bash build-base cmake coreutils curl git \
    libtool linux-headers meson nasm ninja-build perl pkgconf python3 tar unzip zip

# Codecs and font libraries. vcpkg needs ninja-build, rather than Alpine's default Ninja
ENV PATH=/usr/lib/ninja-build/bin:$PATH VCPKG_FORCE_SYSTEM_BINARIES=1
RUN git clone --depth 1 https://github.com/microsoft/vcpkg /opt/vcpkg && /opt/vcpkg/bootstrap-vcpkg.sh
# vcpkg leaves x265's assembly out on amd64, which makes it about three times slower: put it back
RUN mkdir /opt/triplets && cp /opt/vcpkg/triplets/x64-linux.cmake /opt/triplets/ && \
    printf 'if(PORT STREQUAL "x265")\n  set(VCPKG_CMAKE_CONFIGURE_OPTIONS "-DENABLE_ASSEMBLY=ON")\nendif()\n' \
    >> /opt/triplets/x64-linux.cmake
RUN /opt/vcpkg/vcpkg install --x-install-root=/opt/static --overlay-triplets=/opt/triplets \
    freetype fribidi "harfbuzz[core,freetype]" fontconfig libunibreak openssl libxml2 \
    aom dav1d libde265 libvorbis libvpx mp3lame opus x264 "x265[multilib]" && ln -s /opt/static/*-linux /opt/codecs
ENV PKG_CONFIG_LIBDIR=/opt/codecs/lib/pkgconfig

# FFmpeg and the other libraries
RUN git clone --depth 1 --branch v1.12.2 https://github.com/mutablelogic/go-media /opt/go-media
RUN FFMPEG_CONFIG="--enable-libmp3lame --extra-cflags=-I/opt/codecs/include --extra-ldflags=-L/opt/codecs/lib" \
    make -C /opt/go-media

ENV PKG_CONFIG_PATH=/opt/go-media/build/install/lib/pkgconfig
ENV CGO_LDFLAGS_ALLOW="-(W|D|l:).*" CGO_LDFLAGS="-lstdc++"
WORKDIR /usr/src/app
COPY . .
# Threads have a 128KB stack on Alpine, which x265 can overflow: make it 8MB
RUN go build -ldflags '-linkmode external -extldflags "-static -Wl,-z,stack-size=8388608"' -o /app ./cmd/app

FROM scratch
COPY --from=builder /app /app
COPY --from=builder /etc/ssl /etc/ssl
ENTRYPOINT [ "/app" ]
```

`x265[multilib]` encodes 10-bit and 12-bit H.265 as well as 8-bit. `/etc/ssl` has the certificates for HTTPS.

The program runs on any Linux distribution of the same architecture. Fonts aren't in it: subtitles are drawn with the
system's, and aren't drawn, without an error, when there are none. In an empty image, add a font, and a
`fonts.conf` which has its folder in `<dir>`, named by `FONTCONFIG_FILE`.

**Windows:** this hasn't been tried. vcpkg's triplet for cgo's compiler is `x64-mingw-static`.

## Library Images

Each release publishes images of the libraries go-media links with, for amd64 and arm64,
so a project which uses go-media can build on them rather than building FFmpeg and the other
libraries itself. There are two images for each FFmpeg license: `gpl` (with x264, x265 and the
other encoders, as the Makefile builds by default) and `lgpl` (decoders, without the libraries
FFmpeg only allows in a GPL build):

| Image | Contents |
| --- | --- |
| `ghcr.io/mutablelogic/go-media:<version>-<license>-dev` | Debian with the libraries in `/opt/go-media`, their headers and pkg-config files, and the tools to build with them, but no Go |
| `ghcr.io/mutablelogic/go-media:<version>-<license>-runtime` | Debian slim, with only the packages a program linked with the libraries needs to run, and GPU drivers |

The libraries have NVIDIA, VAAPI and Vulkan acceleration. To use a GPU in a container of the runtime image:

| GPU | `docker run` with | Drivers |
| --- | --- | --- |
| NVIDIA | `--gpus all`, or `--runtime nvidia --gpus all` for Vulkan too | The host's, which the [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html) adds |
| AMD, Intel | `--device /dev/dri` | In the image: Mesa's, and Intel's for VAAPI on amd64, which is MIT-licensed but has parts without source |

A container which doesn't run as root also needs the group of the host's device:
`--group-add $(stat -c %g /dev/dri/renderD128)`. `hardware.Devices` returns the [devices](../hardware/README.md)
which a program can use. It always has Mesa's `llvmpipe` for Vulkan, which is the CPU and has `Software` set.

The runtime images have the DejaVu font for subtitles, which doesn't have Chinese, Japanese or Korean. Install
another, such as `fonts-noto-cjk`, to draw those.

The runtime images are built again each week, for Debian's security updates. A project builds
with its own version of Go on the dev image, and runs on the runtime image:

```dockerfile
ARG GO_MEDIA_VERSION=v1.11.6

FROM golang:1.27-trixie AS go
FROM ghcr.io/mutablelogic/go-media:${GO_MEDIA_VERSION}-lgpl-dev AS builder
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:${PATH}
WORKDIR /usr/src/app
COPY . .
RUN go build -o /usr/local/bin/app ./cmd/app

FROM ghcr.io/mutablelogic/go-media:${GO_MEDIA_VERSION}-lgpl-runtime
COPY --from=builder /usr/local/bin/app /usr/local/bin/app
ENTRYPOINT [ "/usr/local/bin/app" ]
```

The dev image sets `PKG_CONFIG_PATH` to `/opt/go-media/lib/pkgconfig`, and the cgo flags
the libraries need. The Debian packages each image installs are listed by
[etc/docker/packages.sh](../etc/docker/packages.sh). To build the images locally, for this
machine's architecture:

```bash
make docker-dev FFMPEG_LICENSE=lgpl       # tags ghcr.io/mutablelogic/go-media:<version>-lgpl-dev
make docker-runtime FFMPEG_LICENSE=lgpl   # tags ghcr.io/mutablelogic/go-media:<version>-lgpl-runtime
```

## Library Archives

To build outside a container, such as in CI, each release also has the libraries as archives,
with their headers, pkg-config files and stamps:

| Archive | Built on | What they link with |
| --- | --- | --- |
| `go-media-<version>-<license>-linux-amd64.tar.gz`, `...-linux-arm64.tar.gz` | Debian trixie, from the dev image | The Debian packages in `debian-packages.txt` |
| `go-media-<version>-<license>-darwin-arm64.tar.gz` | macOS with Homebrew | The Homebrew formulae in `Brewfile` |
| `go-media-<version>-<license>-windows-amd64.zip` | MSYS2's UCRT64 | UCRT64's toolchain, `libde265`, `aom`, `dav1d`, `freetype`, `fribidi`, `harfbuzz` and `libunibreak` |

Unpack one into `build/install`, so `make` doesn't build the libraries again, or anywhere else,
as the pkg-config files are relative to where they are. Then install what they link with, and
build with them:

```bash
mkdir -p build/install
tar -xzf go-media-1.11.6-lgpl-darwin-arm64.tar.gz -C build/install
brew bundle --file build/install/Brewfile    # or on Debian: apt install $(cat build/install/debian-packages.txt)

export PKG_CONFIG_PATH="$PWD/build/install/lib/pkgconfig"
export CGO_LDFLAGS_ALLOW="-(W|D|l:).*" CGO_LDFLAGS="-lstdc++"
go build ./...
```

On Linux, the libraries need a glibc as new as Debian trixie's; on another distribution, the
dev image is the better choice. `make libraries-archive` packages the libraries the same way, on
any platform.
