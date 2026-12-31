# Licenses

go-media is licensed under the [Apache License 2.0](../LICENSE). A binary which includes the libraries it links with
must also comply with their licenses, whose notices are in [NOTICE](../NOTICE). A program which is linked
dynamically with libraries that are installed separately has those of the build which is installed.

| Library | License |
| --- | --- |
| [FFmpeg](https://ffmpeg.org/legal.html) | GPL 3.0 or later, as the Makefile builds it (see below); LGPL 2.1 or later by default |
| [libexif](https://libexif.github.io/) | LGPL 2.1 or later |
| [libheif](https://github.com/strukturag/libheif) | LGPL 3.0 |
| [LibRaw](https://www.libraw.org/) | LGPL 2.1 or CDDL 1.0, with bundled code under BSD and MIT licenses |
| [Chromaprint](https://acoustid.org/chromaprint) | LGPL 2.1, as it includes parts of FFmpeg; its own code is MIT |
| [libfvad](https://github.com/dpirch/libfvad) | BSD 3-clause, with an additional grant of patent rights from Google |
| [libass](https://github.com/libass/libass) | ISC. It links with [FriBidi](https://github.com/fribidi/fribidi), which is LGPL 2.1 or later, FreeType, HarfBuzz and libunibreak |
| [SDL 3](https://www.libsdl.org/) | zlib; `make` doesn't build it |

## FFmpeg as built by the Makefile

The Makefile configures FFmpeg with `--enable-gpl` and `--enable-version3`, for x264, x265 and
OpenSSL 3, which FFmpeg's configure reports as **"GPL version 3 or later"** (it's
`FFMPEG_LICENSE` in `build/ffmpeg-<version>/config.h`). A binary which includes it is licensed
under the [GNU GPL v3](https://www.gnu.org/licenses/gpl-3.0.html), so distributing it means
providing its complete source code under the GPL v3. go-media's own Apache 2.0 code is
compatible with that.

`make FFMPEG_LICENSE=lgpl` builds FFmpeg without `--enable-gpl`, and without the libraries
FFmpeg only allows in a GPL build, such as x264 and x265, which FFmpeg reports as
**"LGPL version 3 or later"**. A binary which includes it is licensed under the
[GNU LGPL v3](https://www.gnu.org/licenses/lgpl-3.0.html), as the `lgpl` library images are.

`make FFMPEG_NONFREE=1` also enables the nonfree components, fdk-aac and libtls, when they're
found. FFmpeg reports such a build as **"nonfree and unredistributable"**, so a binary built
with it is for your own use only.

## LGPL Notice

`make` also builds static libraries of libexif, libheif, LibRaw and Chromaprint,
which are licensed under the LGPL: [v2.1](http://www.gnu.org/licenses/old-licenses/lgpl-2.1.html), except
libheif, which is [v3](https://www.gnu.org/licenses/lgpl-3.0.html) (LibRaw is also available under the CDDL).

**LGPL Compliance:** Under the LGPL, you may:

- Use these libraries for commercial or non-commercial purposes
- Distribute them in their compiled form

**Requirements when distributing binaries:**

1. Include the [NOTICE](../NOTICE) file, the LGPL licenses, and a copy of the
   [GNU GPL v3](https://www.gnu.org/licenses/gpl-3.0.html), which LGPL v3 (libheif) requires
   alongside it
2. Provide access to the source code of the libraries used (available in `build/` after building, such as `build/ffmpeg-8.1.4/` - check the Makefile's `*_VERSION` variables for the exact versions), and, as FFmpeg is GPL, of the whole binary
3. Allow users to relink the application with modified versions of the libraries

The source code of the libraries is automatically downloaded during the build process. See `Makefile` for details.
