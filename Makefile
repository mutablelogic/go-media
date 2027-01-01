# Paths to packages
GO=$(shell which go)
PKG_CONFIG=$(shell which pkg-config)
CURL=$(shell which curl)

# Build with the modules go.mod requires, rather than a go.work workspace's,
# so go mod tidy doesn't change go.mod to match local checkouts. Set
# GOWORK to a go.work file to use a workspace
GOWORK ?= off
export GOWORK

# Curl retry policy for flaky downloads
CURL_RETRY_FLAGS = --fail --location --retry 5 --retry-delay 10 --retry-all-errors

# Default parallelism
JOBS ?= $(shell nproc 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 1)

# Locations
BUILD_DIR ?= build
PREFIX ?= ${BUILD_DIR}/install

# Source version
# libfvad's only release, v1.0, predates its CMake build, so use a commit
FFMPEG_VERSION ?= ffmpeg-8.1.4
SYS_VERSION ?= ffmpeg80
CHROMAPRINT_VERSION ?= chromaprint-1.6.2
LIBASS_VERSION ?= 0.17.5
LIBEXIF_VERSION ?= 0.6.26
LIBRAW_VERSION ?= 0.22.3
LIBHEIF_VERSION ?= 1.23.7
LIBFVAD_VERSION ?= 532ab666c20d3cfda38bca63abbb0f152706c369

# A library is built once for each version: installing it writes its stamp
# in the installation, and removes the stamps of its other versions, so it
# isn't configured or built again while the stamp exists, such as when the
# installation is restored from a cache. Remove the stamp, or the
# installation, to build it again.
STAMP = ${PREFIX}/.stamp
FFMPEG_STAMP = ${STAMP}-ffmpeg-$(FFMPEG_VERSION:ffmpeg-%=%)$(if $(filter lgpl,$(FFMPEG_LICENSE)),-lgpl)
CHROMAPRINT_STAMP = ${STAMP}-chromaprint-$(CHROMAPRINT_VERSION:chromaprint-%=%)
LIBASS_STAMP = ${STAMP}-libass-${LIBASS_VERSION}
LIBRAW_STAMP = ${STAMP}-libraw-${LIBRAW_VERSION}
LIBEXIF_STAMP = ${STAMP}-libexif-${LIBEXIF_VERSION}
LIBHEIF_STAMP = ${STAMP}-libheif-${LIBHEIF_VERSION}
LIBFVAD_STAMP = ${STAMP}-libfvad-${LIBFVAD_VERSION}

# stamp writes the stamp of the library which is installed, and removes the
# stamps of its other versions
define stamp
	@rm -f ${STAMP}-$(1)-*
	@touch $@
endef

# Set OS and Architecture (must be before CGO configuration)
ARCH ?= $(shell arch | tr A-Z a-z | sed 's/x86_64/amd64/' | sed 's/i386/amd64/' | sed 's/armv7l/arm/' | sed 's/aarch64/arm64/')
# Windows sets OS=Windows_NT in the environment, which ?= would keep, so
# replace it
ifeq ($(OS),Windows_NT)
OS := $(shell uname | tr A-Z a-z | sed -E 's/^(msys|mingw|cygwin).*/windows/')
else
OS ?= $(shell uname | tr A-Z a-z | sed -E 's/^(msys|mingw|cygwin).*/windows/')
endif
VERSION ?= $(shell git describe --tags --always | sed 's/^v//')

# Go's build cache keeps the flags which a package was linked with, and doesn't
# notice when the libraries' pkg-config files change, but does for this
CGO_LIBRARIES = -DGO_MEDIA_LIBRARIES=$(shell cat ${PREFIX}/lib/pkgconfig/*.pc 2>/dev/null | cksum | cut -d' ' -f1)

# CGO configuration - set CGO vars for C++ libraries
ifeq ($(OS),darwin)
# Homebrew dependencies whose lib or include dirs aren't found otherwise. Use
# each keg's own dir, not the general Homebrew prefix, which can hold a
# Homebrew-installed ffmpeg that would be used instead of this one.
BREW ?= $(shell command -v brew 2>/dev/null)
BREW_PREFIX = $(if $(BREW),$(shell $(BREW) --prefix 2>/dev/null))
brew_dirs = $(if $(BREW),$(wildcard $(foreach f,$(1),$(shell $(BREW) --prefix $(f) 2>/dev/null)/$(2))))
EXTRA_LIB_DIRS=$(call brew_dirs,gettext libpng lame,lib)
EXTRA_INCLUDE_DIRS=$(call brew_dirs,lame librsvg,include)
CGO_ENV=CGO_CPPFLAGS="${CGO_LIBRARIES} $$CGO_CPPFLAGS" PKG_CONFIG_PATH="$(shell realpath ${PREFIX})/lib/pkgconfig" CGO_LDFLAGS_ALLOW="-(W|D|l:).*" CGO_LDFLAGS="-lstdc++ -Wl,-no_warn_duplicate_libraries $(foreach d,${EXTRA_LIB_DIRS},-L${d})"
FFMPEG_EXTRA_LDFLAGS=--extra-ldflags="$(foreach d,${EXTRA_LIB_DIRS},-L${d})" --extra-cflags="$(foreach d,${EXTRA_INCLUDE_DIRS},-I${d})"
else
CGO_ENV=CGO_CPPFLAGS="${CGO_LIBRARIES} $$CGO_CPPFLAGS" PKG_CONFIG_PATH="$(shell realpath ${PREFIX})/lib/pkgconfig" CGO_LDFLAGS_ALLOW="-(W|D|l:).*" CGO_LDFLAGS="-lstdc++"
FFMPEG_EXTRA_LDFLAGS=
endif

# On Windows, the Video for Windows capture device (vfwcap) isn't built, as it
# links avicap32.dll and msvfw32.dll, which Windows Server Core doesn't have,
# so an executable linked with ffmpeg can't start in a Server Core container.
# The DirectShow (dshow) and screen (gdigrab) capture devices are still built.
ifeq ($(OS),windows)
FFMPEG_PLATFORM_CONFIG=--disable-indev=vfwcap
endif

# FFMPEG_LICENSE is the license FFmpeg is built under. With gpl (the
# default), it's a GPL version 3 build, which can be redistributed under the
# GPL: GPL, for x264 and x265, and version 3, for OpenSSL 3 and the codecs
# which are version 3. With lgpl, it's an LGPL version 3 build, without the
# libraries which FFmpeg only allows in a GPL build (FFMPEG_GPL_LIBRARIES),
# so x264 and x265 aren't built, and nor is any other encoder they'd provide.
# FFMPEG_NONFREE=1 adds the nonfree components, fdk-aac and libtls, which
# makes a build which FFmpeg reports as "nonfree and unredistributable", so
# is only for your own use.
FFMPEG_LICENSE ?= gpl
FFMPEG_NONFREE ?=
ifeq ($(FFMPEG_LICENSE),gpl)
FFMPEG_LICENSE_CONFIG := --enable-gpl --enable-version3 $(if $(FFMPEG_NONFREE),--enable-nonfree)
else ifeq ($(FFMPEG_LICENSE),lgpl)
FFMPEG_LICENSE_CONFIG := --enable-version3 $(if $(FFMPEG_NONFREE),--enable-nonfree)
else
$(error FFMPEG_LICENSE must be gpl or lgpl, not "$(FFMPEG_LICENSE)")
endif

# FFMPEG_LIBPLACEBO=1 enables libplacebo, FFmpeg's GPU video rendering
# filter, when it's found. It isn't enabled otherwise, as the libplacebo
# which Debian trixie and Ubuntu 25.10 have doesn't build with FFmpeg 8,
# which removed av_stream_get_side_data, which its headers fall back to
FFMPEG_LIBPLACEBO ?=

# gpl_library returns an FFmpeg option, only for a GPL build, for a library
# FFmpeg only allows in one (its EXTERNAL_LIBRARY_GPL_LIST)
gpl_library = $(if $(filter gpl,$(FFMPEG_LICENSE)),$(1))

###############################################################################
# TARGETS

# The libraries which the Go packages link with
LIBRARIES = libass ffmpeg chromaprint libexif libraw libheif libfvad

.PHONY: all
all: libraries

.PHONY: libraries
libraries: $(LIBRARIES)

# A program which is linked with each of the libraries, and prints their
# versions, to check that what they link with is there where it's run
LINKCHECK = ${BUILD_DIR}/linkcheck/linkcheck$(if $(filter windows,$(OS)),.exe)

.PHONY: linkcheck
linkcheck: libraries go-dep
	@echo Build ${LINKCHECK}
	@install -d $(dir ${LINKCHECK})
	@${CGO_ENV} ${GO} build -o ${LINKCHECK} ./etc/linkcheck

# Each of the programs in examples
.PHONY: examples
examples: libraries go-dep
	@echo Build ${BUILD_DIR}/examples
	@install -d ${BUILD_DIR}/examples
	@${CGO_ENV} ${GO} build -o ${BUILD_DIR}/examples/ ./examples/...

###############################################################################
# LIBASS

# Download libass sources
${BUILD_DIR}/libass-${LIBASS_VERSION}:
	@if [ ! -d "$(BUILD_DIR)/libass-$(LIBASS_VERSION)" ]; then \
		echo "Downloading libass-$(LIBASS_VERSION)"; \
		$(CURL) $(CURL_RETRY_FLAGS) -o $(BUILD_DIR)/libass-$(LIBASS_VERSION).tar.gz https://github.com/libass/libass/releases/download/$(LIBASS_VERSION)/libass-$(LIBASS_VERSION).tar.gz && \
		tar -xzf $(BUILD_DIR)/libass-$(LIBASS_VERSION).tar.gz -C $(BUILD_DIR); \
	fi

# Configure libass, which needs FreeType, FriBidi and HarfBuzz. The system's fonts
# are from fontconfig on Linux, Core Text on macOS and DirectWrite on Windows, and
# it's an error when there's none. libunibreak, to wrap lines as Unicode does, is
# used when it's found
.PHONY: libass-configure
libass-configure: mkdir pkconfig-dep ${BUILD_DIR}/libass-${LIBASS_VERSION}
	@echo "Configuring libass-${LIBASS_VERSION} => ${PREFIX}"
	@cd ${BUILD_DIR}/libass-${LIBASS_VERSION} && ./configure \
		--prefix="$(shell realpath ${PREFIX})" \
		--enable-static --disable-shared

# Build libass
.PHONY: libass-build
libass-build: libass-configure
	@echo "Building libass-${LIBASS_VERSION} with ${JOBS} jobs"
	@cd $(BUILD_DIR)/libass-$(LIBASS_VERSION) && make -j$(JOBS)

# Install libass
.PHONY: libass-install
libass-install: libass-build
	@echo "Installing libass-${LIBASS_VERSION} => ${PREFIX}"
	@cd $(BUILD_DIR)/libass-$(LIBASS_VERSION) && make install

# Install libass, unless it's installed already
.PHONY: libass
libass: ${LIBASS_STAMP}
${LIBASS_STAMP}:
	@$(MAKE) --no-print-directory libass-install
	$(call stamp,libass)

###############################################################################
# FFMPEG

# Download ffmpeg sources, from ffmpeg.org, or when it can't be reached,
# from FFmpeg's mirror on GitHub, whose release tag is the version with an
# "n", such as n8.1.4, and which is unpacked into FFmpeg-<tag>
FFMPEG_TAG = $(patsubst ffmpeg-%,n%,$(FFMPEG_VERSION))
${BUILD_DIR}/${FFMPEG_VERSION}:
	@if [ ! -d "$(BUILD_DIR)/$(FFMPEG_VERSION)" ]; then \
		echo "Downloading $(FFMPEG_VERSION)"; \
		if $(CURL) --fail --location --connect-timeout 20 -o "$(BUILD_DIR)/ffmpeg.tar.gz" https://ffmpeg.org/releases/$(FFMPEG_VERSION).tar.gz; then \
			tar -xzf "$(BUILD_DIR)/ffmpeg.tar.gz" -C "$(BUILD_DIR)"; \
		else \
			echo "Downloading $(FFMPEG_VERSION) from GitHub, as ffmpeg.org can't be reached" && \
			$(CURL) $(CURL_RETRY_FLAGS) -o "$(BUILD_DIR)/ffmpeg.tar.gz" https://github.com/FFmpeg/FFmpeg/archive/refs/tags/$(FFMPEG_TAG).tar.gz && \
			tar -xzf "$(BUILD_DIR)/ffmpeg.tar.gz" -C "$(BUILD_DIR)" && \
			mv "$(BUILD_DIR)/FFmpeg-$(FFMPEG_TAG)" "$(BUILD_DIR)/$(FFMPEG_VERSION)"; \
		fi && \
		rm -f "$(BUILD_DIR)/ffmpeg.tar.gz"; \
	fi

# Configure ffmpeg, which finds libass where it's installed
.PHONY: ffmpeg-configure
ffmpeg-configure: mkdir pkconfig-dep ${BUILD_DIR}/${FFMPEG_VERSION} libass ffmpeg-dep
	@echo "Configuring ${FFMPEG_VERSION} => ${PREFIX}"	
	@cd ${BUILD_DIR}/${FFMPEG_VERSION} && \
		PKG_CONFIG_PATH="$(shell realpath ${PREFIX})/lib/pkgconfig$${PKG_CONFIG_PATH:+:$$PKG_CONFIG_PATH}" ./configure \
		--disable-doc --disable-programs \
		--prefix="$(shell realpath ${PREFIX})" \
		--enable-static --pkg-config="${PKG_CONFIG}" --pkg-config-flags="--static" --extra-libs="-lpthread" ${FFMPEG_EXTRA_LDFLAGS} \
		${FFMPEG_LICENSE_CONFIG} ${FFMPEG_PLATFORM_CONFIG} ${FFMPEG_CONFIG}
	@$(MAKE) --no-print-directory ffmpeg-hardware-list
	@cat "${FFMPEG_HARDWARE_LIST}"

# Which hardware acceleration FFmpeg is configured with, and which it isn't, as what's
# needed to build it wasn't found. It's installed with FFmpeg. Its configuration doesn't
# have spirv_compiler, which compiles Vulkan's shaders, so that's from whether it has
# anything which configure says needs it
FFMPEG_HARDWARE_LIST = ${BUILD_DIR}/${FFMPEG_VERSION}/hardware.txt
FFMPEG_HARDWARE_INSTALLED = ${PREFIX}/share/go-media/hardware.txt
ifeq ($(OS),darwin)
FFMPEG_HARDWARE = videotoolbox
else ifeq ($(OS),windows)
FFMPEG_HARDWARE = d3d11va d3d12va mediafoundation nvenc nvdec cuda_llvm amf libvpl vulkan spirv_compiler
else
FFMPEG_HARDWARE = nvenc nvdec cuda_llvm vaapi libvpl vulkan spirv_compiler
endif
.PHONY: ffmpeg-hardware-list
ffmpeg-hardware-list:
	@found=""; missing=""; \
	for name in ${FFMPEG_HARDWARE}; do \
		config=$$name; test $$name != spirv_compiler || \
			config="$$(sed -nE 's/^([a-z0-9_]+)_(deps|select)=".*spirv_compiler.*/\1/p' ${BUILD_DIR}/${FFMPEG_VERSION}/configure | paste -sd '|' -)"; \
		if grep -qiE "^#define CONFIG_($$config) 1" ${BUILD_DIR}/${FFMPEG_VERSION}/config.h ${BUILD_DIR}/${FFMPEG_VERSION}/config_components.h; then \
			found="$$found $$name"; \
		else \
			missing="$$missing $$name"; \
		fi; \
	done; \
	{ echo "FFmpeg hardware acceleration:$${found:- none}"; \
	test -z "$$missing" || echo "Not found, so not built:$$missing (see docs/building.md)"; } > "${FFMPEG_HARDWARE_LIST}"

# Print which hardware acceleration the installed FFmpeg has
.PHONY: ffmpeg-hardware
ffmpeg-hardware:
	@test -f "${FFMPEG_HARDWARE_INSTALLED}" || { echo "${FFMPEG_HARDWARE_INSTALLED} isn't there: run make ffmpeg" >&2; exit 1; }
	@cat "${FFMPEG_HARDWARE_INSTALLED}"

# Build ffmpeg
.PHONY: ffmpeg-build
ffmpeg-build: ffmpeg-configure
	@echo "Building ${FFMPEG_VERSION} with ${JOBS} jobs"
	@cd $(BUILD_DIR)/$(FFMPEG_VERSION) && make -j$(JOBS)

# Install ffmpeg
.PHONY: ffmpeg-install
ffmpeg-install: ffmpeg-build
	@echo "Installing ${FFMPEG_VERSION} => ${PREFIX}"
	@cd $(BUILD_DIR)/$(FFMPEG_VERSION) && make install
	@install -d "$(dir ${FFMPEG_HARDWARE_INSTALLED})" && cp "${FFMPEG_HARDWARE_LIST}" "${FFMPEG_HARDWARE_INSTALLED}"

# Install ffmpeg, unless it's installed already, and again when libass, which
# it's built with, is installed after it
.PHONY: ffmpeg
ffmpeg: ${FFMPEG_STAMP}
${FFMPEG_STAMP}: ${LIBASS_STAMP}
	@$(MAKE) --no-print-directory ffmpeg-install
	$(call stamp,ffmpeg)

###############################################################################
# CHROMAPRINT

# Download chromaprint sources
${BUILD_DIR}/${CHROMAPRINT_VERSION}:
	@if [ ! -d "$(BUILD_DIR)/$(CHROMAPRINT_VERSION)" ]; then \
		echo "Downloading $(CHROMAPRINT_VERSION)"; \
		mkdir -p $(BUILD_DIR)/${CHROMAPRINT_VERSION}; \
		$(CURL) $(CURL_RETRY_FLAGS) -o $(BUILD_DIR)/chromaprint.tar.gz https://github.com/acoustid/chromaprint/releases/download/v$(patsubst chromaprint-%,%,$(CHROMAPRINT_VERSION))/$(CHROMAPRINT_VERSION).tar.gz; \
		tar -xzf $(BUILD_DIR)/chromaprint.tar.gz -C $(BUILD_DIR); \
		rm -f $(BUILD_DIR)/chromaprint.tar.gz; \
	fi

# Configure chromaprint. FFmpeg 8.0 removed avfft, so use vDSP on macOS, and
# chromaprint's bundled kissfft elsewhere
ifeq ($(shell uname -s),Darwin)
    FFT_LIB := vdsp
else
    FFT_LIB := kissfft
endif

.PHONY: chromaprint-configure
chromaprint-configure: mkdir ${BUILD_DIR}/${CHROMAPRINT_VERSION} ffmpeg
	@echo "Configuring ${CHROMAPRINT_VERSION} => ${PREFIX} (FFT_LIB=$(FFT_LIB))"
	FFMPEG_DIR="$(shell realpath ${PREFIX})" cmake \
		-DCMAKE_POLICY_VERSION_MINIMUM=3.5 \
		-DCMAKE_BUILD_TYPE=Release \
		-DBUILD_SHARED_LIBS=0 \
		-DBUILD_TESTS=0 \
		-DBUILD_TOOLS=0 \
		-DFFT_LIB=$(FFT_LIB) \
		-DFFMPEG_ROOT="$(shell realpath ${PREFIX})" \
		-DCMAKE_PREFIX_PATH="$(shell realpath ${PREFIX})" \
		-DCMAKE_LIBRARY_PATH="$(shell realpath ${PREFIX})/lib" \
		-DCMAKE_INCLUDE_PATH="$(shell realpath ${PREFIX})/include" \
		--install-prefix "$(shell realpath ${PREFIX})" \
		-S ${BUILD_DIR}/${CHROMAPRINT_VERSION} \
		-B ${BUILD_DIR}/${CHROMAPRINT_VERSION}/build

# Build chromaprint, with cmake --build as cmake may generate Ninja files
# rather than a Makefile (eg. MSYS2)
.PHONY: chromaprint-build
chromaprint-build: chromaprint-configure
	@echo "Building ${CHROMAPRINT_VERSION} with ${JOBS} jobs"
	@cmake --build ${BUILD_DIR}/${CHROMAPRINT_VERSION}/build -j$(JOBS)

# Install chromaprint, adding C++ and libavutil to its pkg-config libs
.PHONY: chromaprint-install
chromaprint-install: chromaprint-build
	@echo "Installing ${CHROMAPRINT_VERSION} => ${PREFIX}"
	@cmake --install ${BUILD_DIR}/${CHROMAPRINT_VERSION}/build
	@sed -i.bak 's/Libs: -L\${libdir} -lchromaprint/Libs: -L\${libdir} -lchromaprint -lstdc++ -lavutil/g' "${PREFIX}/lib/pkgconfig/libchromaprint.pc"
	@rm -f "${PREFIX}/lib/pkgconfig/libchromaprint.pc.bak"

# Install chromaprint, unless it's installed already, and again when ffmpeg,
# which it's built with, is installed after it
.PHONY: chromaprint
chromaprint: ${CHROMAPRINT_STAMP}
${CHROMAPRINT_STAMP}: ${FFMPEG_STAMP}
	@$(MAKE) --no-print-directory chromaprint-install
	$(call stamp,chromaprint)

###############################################################################
# LIBRAW

# Download libraw sources. The archive's LibRaw folder is renamed through
# another name, as on Windows, whose names ignore case, it's the same folder
${BUILD_DIR}/libraw-${LIBRAW_VERSION}:
	if [ ! -d "$(BUILD_DIR)/libraw-$(LIBRAW_VERSION)" ]; then \
		echo "Downloading $(LIBRAW_VERSION)"; \
		$(CURL) $(CURL_RETRY_FLAGS) -o $(BUILD_DIR)/libraw.tar.gz https://www.libraw.org/data/LibRaw-${LIBRAW_VERSION}.tar.gz; \
		tar -xzf $(BUILD_DIR)/libraw.tar.gz -C $(BUILD_DIR); \
		rm -f $(BUILD_DIR)/libraw.tar.gz; \
		mv $(BUILD_DIR)/LibRaw-${LIBRAW_VERSION} $(BUILD_DIR)/libraw-${LIBRAW_VERSION}.tmp; \
		mv $(BUILD_DIR)/libraw-${LIBRAW_VERSION}.tmp $(BUILD_DIR)/libraw-${LIBRAW_VERSION}; \
	fi

# Without OpenMP: its -fopenmp makes Go scan the working directory for GCC
# spec files, and libexif's sources in the build folder have one
.PHONY: libraw-configure
libraw-configure: mkdir ${BUILD_DIR}/libraw-${LIBRAW_VERSION}
	@echo "Configuring ${LIBRAW_VERSION} => ${PREFIX}"
	@cd ${BUILD_DIR}/libraw-${LIBRAW_VERSION} && ./configure \
		--prefix="$(shell realpath ${PREFIX})" \
		--enable-static --disable-shared --disable-openmp \
		LIBS="$(if $(filter darwin,$(OS)),-lc++,-lstdc++)"

# Build libraw
.PHONY: libraw-build
libraw-build: libraw-configure
	@echo "Building libraw-${LIBRAW_VERSION} with ${JOBS} jobs"
	@cd $(BUILD_DIR)/libraw-$(LIBRAW_VERSION) && make -j$(JOBS) lib/libraw.la lib/libraw_r.la

# Install libraw, appending -lz (DNG deflate) and -lm to its pkg-config libs,
# and -lws2_32 on Windows (for htonl/ntohl)
.PHONY: libraw-install
libraw-install: libraw-build
	@echo "Installing ${LIBRAW_VERSION} => ${PREFIX}"
	@cd $(BUILD_DIR)/libraw-$(LIBRAW_VERSION) && make install
	@sed -i.bak '/^Libs:/ s/$$/ -lz -lm$(if $(filter windows,${OS}), -lws2_32)/' "${PREFIX}/lib/pkgconfig/libraw.pc"
	@rm -f "${PREFIX}/lib/pkgconfig/libraw.pc.bak"
	@${GO} clean -cache

# Install libraw, unless it's installed already
.PHONY: libraw
libraw: ${LIBRAW_STAMP}
${LIBRAW_STAMP}:
	@$(MAKE) --no-print-directory libraw-install
	$(call stamp,libraw)

###############################################################################
# LIBEXIF

# Download libexif sources
${BUILD_DIR}/libexif-${LIBEXIF_VERSION}:
	@if [ ! -d "$(BUILD_DIR)/libexif-$(LIBEXIF_VERSION)" ]; then \
		echo "Downloading $(LIBEXIF_VERSION)"; \
		mkdir -p $(BUILD_DIR)/libexif-${LIBEXIF_VERSION}; \
		$(CURL) $(CURL_RETRY_FLAGS) -o $(BUILD_DIR)/libexif.tar.gz https://github.com/libexif/libexif/releases/download/v$(LIBEXIF_VERSION)/libexif-$(LIBEXIF_VERSION).tar.gz; \
		tar -xzf $(BUILD_DIR)/libexif.tar.gz -C $(BUILD_DIR); \
		rm -f $(BUILD_DIR)/libexif.tar.gz; \
	fi

.PHONY: libexif-configure
# --disable-nls: translated strings aren't needed, and would require -lintl
# where gettext is found (eg. MSYS2)
libexif-configure: mkdir ${BUILD_DIR}/libexif-${LIBEXIF_VERSION}
	@echo "Configuring libexif-${LIBEXIF_VERSION} => ${PREFIX}"
	@cd ${BUILD_DIR}/libexif-${LIBEXIF_VERSION} && ./configure \
		--disable-docs --disable-nls --enable-year2038  \
		--prefix="$(shell realpath ${PREFIX})" \
		--enable-static --disable-shared

# Build libexif
.PHONY: libexif-build
libexif-build: libexif-configure
	@echo "Building libexif-${LIBEXIF_VERSION} with ${JOBS} jobs"
	@cd $(BUILD_DIR)/libexif-$(LIBEXIF_VERSION) && make -j$(JOBS)

# Install libexif
.PHONY: libexif-install
libexif-install: libexif-build
	@echo "Installing libexif-${LIBEXIF_VERSION} => ${PREFIX}"
	@cd $(BUILD_DIR)/libexif-$(LIBEXIF_VERSION) && make install
	@sed -i.bak 's|-lexif$$|-lexif -lm|' "${PREFIX}/lib/pkgconfig/libexif.pc"
	@rm -f "${PREFIX}/lib/pkgconfig/libexif.pc.bak"

# Install libexif, unless it's installed already
.PHONY: libexif
libexif: ${LIBEXIF_STAMP}
${LIBEXIF_STAMP}:
	@$(MAKE) --no-print-directory libexif-install
	$(call stamp,libexif)

###############################################################################
# LIBHEIF

# Download libheif sources
${BUILD_DIR}/libheif-${LIBHEIF_VERSION}:
	@if [ ! -d "$(BUILD_DIR)/libheif-$(LIBHEIF_VERSION)" ]; then \
		echo "Downloading $(LIBHEIF_VERSION)"; \
		mkdir -p $(BUILD_DIR)/libheif-${LIBHEIF_VERSION}; \
		$(CURL) $(CURL_RETRY_FLAGS) -o $(BUILD_DIR)/libheif.tar.gz https://github.com/strukturag/libheif/releases/download/v$(LIBHEIF_VERSION)/libheif-$(LIBHEIF_VERSION).tar.gz; \
		tar -xzf $(BUILD_DIR)/libheif.tar.gz -C $(BUILD_DIR); \
		rm -f $(BUILD_DIR)/libheif.tar.gz; \
	fi

.PHONY: libheif-configure
libheif-configure: mkdir pkconfig-dep ${BUILD_DIR}/libheif-${LIBHEIF_VERSION} ffmpeg libheif-dep
	@echo "Configuring libheif-${LIBHEIF_VERSION} => ${PREFIX}"
	@cmake \
		-DCMAKE_POLICY_VERSION_MINIMUM=3.5 \
		-DCMAKE_BUILD_TYPE=Release \
		-DBUILD_SHARED_LIBS=0 \
		-DCMAKE_INSTALL_PREFIX="$(shell realpath ${PREFIX})" \
		-DCMAKE_PREFIX_PATH="$(shell realpath ${PREFIX})" \
		-DCMAKE_LIBRARY_PATH="$(shell realpath ${PREFIX})/lib" \
		-DCMAKE_INCLUDE_PATH="$(shell realpath ${PREFIX})/include" \
		${LIBHEIF_CONFIG} \
		-S ${BUILD_DIR}/libheif-${LIBHEIF_VERSION} \
		-B ${BUILD_DIR}/libheif-${LIBHEIF_VERSION}

# Build libheif
.PHONY: libheif-build
libheif-build: libheif-configure
	@echo "Building libheif-${LIBHEIF_VERSION} with ${JOBS} jobs"
	@cmake --build ${BUILD_DIR}/libheif-${LIBHEIF_VERSION} -j$(JOBS)

# Install libheif
.PHONY: libheif-install
libheif-install: libheif-build
	@echo "Installing libheif-${LIBHEIF_VERSION} => ${PREFIX}"
	@cmake --install ${BUILD_DIR}/libheif-${LIBHEIF_VERSION}
	@if ! grep -q 'libavcodec' "${PREFIX}/lib/pkgconfig/libheif.pc"; then \
		sed -i.bak 's/^Requires.private:[[:space:]]*/Requires.private: libavcodec libavformat libavutil /' "${PREFIX}/lib/pkgconfig/libheif.pc"; \
		rm -f "${PREFIX}/lib/pkgconfig/libheif.pc.bak"; \
	fi

# Install libheif, unless it's installed already, and again when ffmpeg,
# which it's built with, is installed after it
.PHONY: libheif
libheif: ${LIBHEIF_STAMP}
${LIBHEIF_STAMP}: ${FFMPEG_STAMP}
	@$(MAKE) --no-print-directory libheif-install
	$(call stamp,libheif)

###############################################################################
# LIBFVAD

# Download libfvad sources
${BUILD_DIR}/libfvad-${LIBFVAD_VERSION}:
	@if [ ! -d "$(BUILD_DIR)/libfvad-$(LIBFVAD_VERSION)" ]; then \
		echo "Downloading libfvad-$(LIBFVAD_VERSION)"; \
		$(CURL) $(CURL_RETRY_FLAGS) -o $(BUILD_DIR)/libfvad.tar.gz https://github.com/dpirch/libfvad/archive/$(LIBFVAD_VERSION).tar.gz; \
		tar -xzf $(BUILD_DIR)/libfvad.tar.gz -C $(BUILD_DIR); \
		rm -f $(BUILD_DIR)/libfvad.tar.gz; \
	fi

.PHONY: libfvad-configure
libfvad-configure: mkdir ${BUILD_DIR}/libfvad-${LIBFVAD_VERSION}
	@echo "Configuring libfvad-${LIBFVAD_VERSION} => ${PREFIX}"
	@cmake \
		-DCMAKE_POLICY_VERSION_MINIMUM=3.5 \
		-DCMAKE_BUILD_TYPE=Release \
		-DCMAKE_INSTALL_PREFIX="$(shell realpath ${PREFIX})" \
		-S ${BUILD_DIR}/libfvad-${LIBFVAD_VERSION} \
		-B ${BUILD_DIR}/libfvad-${LIBFVAD_VERSION}/build

# Build libfvad
.PHONY: libfvad-build
libfvad-build: libfvad-configure
	@echo "Building libfvad-${LIBFVAD_VERSION} with ${JOBS} jobs"
	@cmake --build ${BUILD_DIR}/libfvad-${LIBFVAD_VERSION}/build -j$(JOBS)

# Install libfvad, and write its pkg-config file, which only its autotools
# build installs
.PHONY: libfvad-install
libfvad-install: libfvad-build
	@echo "Installing libfvad-${LIBFVAD_VERSION} => ${PREFIX}"
	@cmake --install ${BUILD_DIR}/libfvad-${LIBFVAD_VERSION}/build
	@install -d "${PREFIX}/lib/pkgconfig"
	@printf '%s\n' \
		'prefix=$(shell realpath ${PREFIX})' \
		'libdir=$${prefix}/lib' \
		'includedir=$${prefix}/include' \
		'' \
		'Name: libfvad' \
		'Description: Voice activity detection (VAD) library' \
		'URL: https://github.com/dpirch/libfvad' \
		'Version: 1.0.1' \
		'Libs: -L$${libdir} -lfvad' \
		'Cflags: -I$${includedir}' \
		> "${PREFIX}/lib/pkgconfig/libfvad.pc"

# Install libfvad, unless it's installed already
.PHONY: libfvad
libfvad: ${LIBFVAD_STAMP}
${LIBFVAD_STAMP}:
	@$(MAKE) --no-print-directory libfvad-install
	$(call stamp,libfvad)

###############################################################################
# MUSAN

# MUSAN is a corpus of speech, music and noise (https://www.openslr.org/17/),
# which test-musan uses to show how well the segmenter classifies audio. It's
# an 11GB download, which make clean removes along with the rest of the build.
# MUSAN_LIMIT is the number of files for each label, or zero for all of them
MUSAN_DIR ?= ${BUILD_DIR}/musan
MUSAN_LIMIT ?= 50
MUSAN_STAMP = ${MUSAN_DIR}/.stamp

# Download and extract MUSAN, resuming a download which was interrupted
${MUSAN_STAMP}:
	@echo "Downloading MUSAN => ${MUSAN_DIR}"
	@install -d ${MUSAN_DIR}
	@${CURL} ${CURL_RETRY_FLAGS} -C - -o ${MUSAN_DIR}.tar.gz https://www.openslr.org/resources/17/musan.tar.gz
	@echo "Extracting MUSAN => ${MUSAN_DIR}"
	@tar -xzf ${MUSAN_DIR}.tar.gz -C ${MUSAN_DIR} --strip-components=1
	@rm -f ${MUSAN_DIR}.tar.gz
	@touch $@

.PHONY: musan
musan: ${MUSAN_STAMP}

###############################################################################
# TESTS

.PHONY: test
test: libraries test-ffmpeg test-chromaprint test-exif test-raw test-heif test-libfvad test-libass test-profile test-examples test-linkcheck

.PHONY: test-chromaprint
test-chromaprint: chromaprint
	@echo ... test sys/chromaprint
	@${CGO_ENV} ${GO} test ${ARGS} ./sys/chromaprint

.PHONY: test-libfvad
# segmenter depends on ffmpeg and libfvad, so is tested here
test-libfvad: ffmpeg libfvad
	@echo ... test sys/libfvad segmenter
	@${CGO_ENV} ${GO} test ${ARGS} ./sys/libfvad
	@${CGO_ENV} ${GO} test ${ARGS} ./segmenter/...

.PHONY: test-libass
test-libass: libass
	@echo ... test sys/libass
	@${CGO_ENV} ${GO} test ${ARGS} ./sys/libass

.PHONY: test-musan
# Classify the MUSAN corpus, writing the stats of each segment to a CSV file
test-musan: ffmpeg libfvad musan
	@echo ... classify ${MUSAN_DIR}
	@${CGO_ENV} MUSAN_DIR="$(abspath ${MUSAN_DIR})" MUSAN_LIMIT=${MUSAN_LIMIT} MUSAN_CSV="$(abspath ${MUSAN_DIR}).csv" \
		${GO} test -count=1 -timeout 2h -v -run Test_Musan ./segmenter

.PHONY: test-exif
test-exif: libexif
	@echo ... test sys/libexif
	@${CGO_ENV} ${GO} test ${ARGS} ./sys/libexif

.PHONY: test-raw
test-raw: libraw
	@echo ... test sys/libraw
	@${CGO_ENV} ${GO} test ${ARGS} ./sys/libraw

.PHONY: test-heif
test-heif: libheif
	@echo ... test sys/libheif
	@${CGO_ENV} ${GO} test ${ARGS} ./sys/libheif

.PHONY: test-ffmpeg
test-ffmpeg: go-dep go-tidy ffmpeg
	@echo ... test sys/${SYS_VERSION} reader writer frame thumbnailer graph hardware
	@${CGO_ENV} ${GO} test ${ARGS} ./sys/${SYS_VERSION}
	@${CGO_ENV} ${GO} test ${ARGS} ./internal/... ./log
	@${CGO_ENV} ${GO} test ${ARGS} ./reader/...
	@${CGO_ENV} ${GO} test ${ARGS} ./writer/...
	@${CGO_ENV} ${GO} test ${ARGS} ./frame/...
	@${CGO_ENV} ${GO} test ${ARGS} ./thumbnailer/...
	@${CGO_ENV} ${GO} test ${ARGS} ./graph/...
	@${CGO_ENV} ${GO} test ${ARGS} ./hardware/...

.PHONY: test-profile
test-profile: ffmpeg
	@echo ... test go-media profile
	@${CGO_ENV} ${GO} test ${ARGS} .
	@${CGO_ENV} ${GO} test ${ARGS} ./profile/...

.PHONY: test-examples
# Build the examples, and run those which don't need hardware or a network. The
# result isn't cached, as go test doesn't know about the programs it builds
test-examples: ffmpeg chromaprint libfvad
	@echo ... test examples
	@${CGO_ENV} ${GO} test -count=1 ${ARGS} ./examples

.PHONY: test-linkcheck
test-linkcheck: linkcheck
	@echo ... run ${LINKCHECK}
	@${LINKCHECK}

###############################################################################
# LIBRARIES ARCHIVE

# Package the libraries go-media links with, as installed in PREFIX with their
# headers, pkg-config files and stamps, as an archive which can be unpacked
# anywhere, as the pkg-config files are made relative to where they are, with
# ${pcfiledir}. Unpacked into build/install, make doesn't build them again.
# It's a zip on Windows, and a tar.gz otherwise. The install path is replaced
# in the form it's in and, under MSYS2, the form Windows tools such as cmake
# write. What they link with is installed separately: on macOS, Homebrew's
# paths are made the ones which don't change with a formula's version, and
# the formulae are listed in a Brewfile, for brew bundle, and on Debian, the
# packages are listed in debian-packages.txt, for apt. The programs and
# examples the libraries install, and libtool's files, which name the paths
# they were built in, aren't needed to build with, so aren't included
LIBRARIES_ARCHIVE = ${BUILD_DIR}/go-media-${VERSION}-${FFMPEG_LICENSE}-${OS}-${ARCH}.$(if $(filter windows,${OS}),zip,tar.gz)
LIBRARIES_DIR = ${BUILD_DIR}/archive

.PHONY: libraries-archive
libraries-archive: libraries
	$(if $(VERSION),,$(error The version is empty, as there's no git: set VERSION))
	@echo "Packaging ${PREFIX} => ${LIBRARIES_ARCHIVE}"
	@rm -rf "${LIBRARIES_DIR}" "${LIBRARIES_ARCHIVE}" && install -d "${LIBRARIES_DIR}"
	@cp -Rp "${PREFIX}/." "${LIBRARIES_DIR}/"
	@rm -rf "${LIBRARIES_DIR}/bin" "${LIBRARIES_DIR}/share/ffmpeg" "${LIBRARIES_DIR}"/lib/*.la
	@prefix="$$(realpath "${PREFIX}")"; windows="$$(cygpath -m "$$prefix" 2>/dev/null || true)"; \
	for f in "${LIBRARIES_DIR}"/lib/pkgconfig/*.pc; do \
		sed -i.bak -e "s|$$prefix|\$${pcfiledir}/../..|g" $${windows:+-e "s|$$windows|\$${pcfiledir}/../..|g"} "$$f" && rm -f "$$f.bak"; \
	done
	@brew="${BREW_PREFIX}"; if [ -n "$$brew" ]; then \
		for f in "${LIBRARIES_DIR}"/lib/pkgconfig/*.pc; do \
			sed -i.bak -E -e "s|$$brew/Cellar/([^/]+)/[^/]+|$$brew/opt/\1|g" "$$f" && rm -f "$$f.bak"; \
		done; \
		PKG_CONFIG="${PKG_CONFIG}" etc/scripts/brewfile.sh "${PREFIX}" > "${LIBRARIES_DIR}/Brewfile"; \
	fi
	@if [ "${OS}" = linux ] && [ -f /etc/debian_version ]; then \
		etc/docker/packages.sh dev ${FFMPEG_LICENSE} | tr ' ' '\n' > "${LIBRARIES_DIR}/debian-packages.txt"; \
	fi
	@install -d "${LIBRARIES_DIR}/share/doc/go-media" && cp LICENSE NOTICE etc/licenses/GPL-3.0.txt "${LIBRARIES_DIR}/share/doc/go-media/"
ifeq (${OS},windows)
	@cd "${LIBRARIES_DIR}" && zip -qr "$(abspath ${LIBRARIES_ARCHIVE})" .
else
	@tar -czf "${LIBRARIES_ARCHIVE}" -C "${LIBRARIES_DIR}" .
endif
	@rm -rf "${LIBRARIES_DIR}"

###############################################################################
# DOCKER

# Build Linux images for this machine's architecture with etc/docker/Dockerfile.linux:
# the images of the libraries go-media links with, built under FFMPEG_LICENSE,
# to build with (make docker-dev) and to run with (make docker-runtime)
DOCKER ?= $(shell which docker)
DOCKER_LIBRARIES_REPO ?= ghcr.io/mutablelogic/go-media
DOCKER_SPDX = Apache-2.0 AND $(if $(filter lgpl,$(FFMPEG_LICENSE)),LGPL,GPL)-3.0-or-later
docker_build = ${DOCKER} build --file etc/docker/Dockerfile.linux --platform linux/${ARCH} \
	--build-arg ARCH=${ARCH} --build-arg LICENSE=${FFMPEG_LICENSE} --build-arg "SPDX=${DOCKER_SPDX}" \
	--target $(1) --tag $(2) .

.PHONY: docker-dev
docker-dev: docker-dep
	@echo "Building ${DOCKER_LIBRARIES_REPO}:${VERSION}-${FFMPEG_LICENSE}-dev"
	@$(call docker_build,dev,${DOCKER_LIBRARIES_REPO}:${VERSION}-${FFMPEG_LICENSE}-dev)

.PHONY: docker-runtime
docker-runtime: docker-dep
	@echo "Building ${DOCKER_LIBRARIES_REPO}:${VERSION}-${FFMPEG_LICENSE}-runtime"
	@$(call docker_build,runtime,${DOCKER_LIBRARIES_REPO}:${VERSION}-${FFMPEG_LICENSE}-runtime)

###############################################################################
# DEPENDENCIES, ETC

.PHONY: docker-dep
docker-dep:
	@test -f "$(DOCKER)" && test -x "$(DOCKER)" || (echo "Missing docker binary" && exit 1)

.PHONY: go-dep
go-dep:
	@test -f "$(GO)" && test -x "$(GO)"  || (echo "Missing go binary" && exit 1)

.PHONY: pkconfig-dep
pkconfig-dep:
	@test -f "$(PKG_CONFIG)" && test -x "$(PKG_CONFIG)"  || (echo "Missing pkg-config binary" && exit 1)


.PHONY: mkdir
mkdir:
	@echo Mkdir ${BUILD_DIR}
	@install -d ${BUILD_DIR}
	@install -d ${PREFIX}

.PHONY: go-tidy
go-tidy: go-dep
	@echo Tidy
	@install -d ${BUILD_DIR}
	@echo 'module buildartifacts' > ${BUILD_DIR}/go.mod
	@${GO} mod tidy

.PHONY: clean
clean: go-tidy
	@echo Clean
	@rm -fr $(BUILD_DIR)

# Check for FFmpeg dependencies
.PHONY: ffmpeg-dep
ffmpeg-dep:
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) --enable-libass)
	$(if $(FFMPEG_NONFREE),$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists fdk-aac && echo "--enable-libfdk-aac")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists lame && echo "--enable-libmp3lame"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists freetype2 && echo "--enable-libfreetype"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists vorbis && echo "--enable-libvorbis"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists opus && echo "--enable-libopus"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(call gpl_library,$(shell ${PKG_CONFIG} --exists x264 && echo "--enable-libx264")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(call gpl_library,$(shell ${PKG_CONFIG} --exists x265 && echo "--enable-libx265")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(call gpl_library,$(shell ${PKG_CONFIG} --exists xvid && echo "--enable-libxvid")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists vpx && echo "--enable-libvpx"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libgcrypt && echo "--enable-gcrypt"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists aom && echo "--enable-libaom"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libbluray && echo "--enable-libbluray"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --atleast-version=1.0.0 dav1d && echo "--enable-libdav1d"))
# Not Vulkan older than FFmpeg 8.1 accepts, such as Ubuntu 24.04's 1.3.275
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --atleast-version=1.3.277 vulkan && echo "--enable-vulkan"))
# Not with libmfx, which FFmpeg can't have as well
	$(if $(filter --enable-libmfx --disable-libvpl,$(FFMPEG_CONFIG)),,$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --atleast-version=2.6 vpl && echo "--enable-libvpl")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists zvbi-0.2 && echo "--enable-libzvbi"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists soxr && echo "--enable-libsoxr"))
# Not with Homebrew's openjpeg, which fails to link statically
	$(if $(and $(BREW_PREFIX),$(filter $(BREW_PREFIX)/%,$(shell ${PKG_CONFIG} --variable=libdir libopenjp2 2>/dev/null))),,$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libopenjp2 && echo "--enable-libopenjpeg")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists rav1e && echo "--enable-librav1e"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists SvtAv1Enc && echo "--enable-libsvtav1"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists srt && echo "--enable-libsrt"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libwebp && echo "--enable-libwebp"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists zimg && echo "--enable-libzimg"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(call gpl_library,$(shell ${PKG_CONFIG} --exists vidstab && echo "--enable-libvidstab")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libvmaf && echo "--enable-libvmaf"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists openh264 && echo "--enable-libopenh264"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists gsm && echo "--enable-libgsm"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists speex && echo "--enable-libspeex"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists twolame && echo "--enable-libtwolame"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists theora && echo "--enable-libtheora"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists shine && echo "--enable-libshine"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libilbc && echo "--enable-libilbc"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists codec2 && echo "--enable-libcodec2"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists lc3 && echo "--enable-liblc3"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libmysofa && echo "--enable-libmysofa"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libgme && echo "--enable-libgme"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libmodplug && echo "--enable-libmodplug"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libopenmpt && echo "--enable-libopenmpt"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists opencore-amrnb && echo "--enable-libopencore-amrnb"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists opencore-amrwb && echo "--enable-libopencore-amrwb"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists vo-amrwbenc && echo "--enable-libvo-amrwbenc"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(call gpl_library,$(shell ${PKG_CONFIG} --exists rubberband && echo "--enable-librubberband")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libbs2b && echo "--enable-libbs2b"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists kvazaar && echo "--enable-libkvazaar"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(call gpl_library,$(shell ${PKG_CONFIG} --exists davs2 && echo "--enable-libdavs2")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists uavs3d && echo "--enable-libuavs3d"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(call gpl_library,$(shell ${PKG_CONFIG} --exists xavs2 && echo "--enable-libxavs2")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists vvenc && echo "--enable-libvvenc"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists xeve && echo "--enable-libxeve"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists xevd && echo "--enable-libxevd"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists oapv && echo "--enable-liboapv"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libjxl && echo "--enable-libjxl"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists fontconfig && echo "--enable-libfontconfig"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists fribidi && echo "--enable-libfribidi"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists harfbuzz && echo "--enable-libharfbuzz"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists aribb24 && echo "--enable-libaribb24"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libaribcaption && echo "--enable-libaribcaption"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists caca && echo "--enable-libcaca"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists librsvg-2.0 && echo "--enable-librsvg"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists lcms2 && echo "--enable-lcms2"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists lensfun && echo "--enable-liblensfun"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists tesseract && echo "--enable-libtesseract"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libqrencode && echo "--enable-libqrencode"))
	$(if $(FFMPEG_LIBPLACEBO),$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libplacebo && echo "--enable-libplacebo")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists openssl && echo "--enable-openssl"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists mbedtls && echo "--enable-mbedtls"))
	$(if $(FFMPEG_NONFREE),$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libtls && echo "--enable-libtls")))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists librtmp && echo "--enable-librtmp"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libssh && echo "--enable-libssh"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists librist && echo "--enable-librist"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists librabbitmq && echo "--enable-librabbitmq"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libzmq && echo "--enable-libzmq"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libxml-2.0 && echo "--enable-libxml2"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists smbclient && echo "--enable-libsmbclient"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists snappy && echo "--enable-libsnappy"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists dvdread && echo "--enable-libdvdread"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists dvdnav && echo "--enable-libdvdnav"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libcdio libcdio_paranoia && echo "--enable-libcdio"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libpulse && echo "--enable-libpulse"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists jack && echo "--enable-libjack"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libv4l2 && echo "--enable-libv4l2"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libdc1394-2 && echo "--enable-libdc1394"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libiec61883 && echo "--enable-libiec61883"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists openal && echo "--enable-openal"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists openvino && echo "--enable-libopenvino"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists opencv4 && echo "--enable-libopencv"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists pocketsphinx && echo "--enable-pocketsphinx"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists vapoursynth && echo "--enable-vapoursynth"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists lilv-0 && echo "--enable-lv2"))
	$(eval FFMPEG_CONFIG := $(FFMPEG_CONFIG) $(shell ${PKG_CONFIG} --exists libklvanc && echo "--enable-libklvanc"))
	@echo "FFmpeg configuration: $(FFMPEG_CONFIG)"

# Check for libheif dependencies
.PHONY: libheif-dep
libheif-dep:
	$(eval LIBHEIF_CONFIG := -DENABLE_PLUGIN_LOADING=OFF -DWITH_EXAMPLES=OFF -DBUILD_TESTING=OFF -DBUILD_DOCUMENTATION=OFF)
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_GDK_PIXBUF=OFF)
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_LIBSHARPYUV=OFF)
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_LIBDE265=$(shell ${PKG_CONFIG} --exists libde265 && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_X265=$(shell ${PKG_CONFIG} --exists x265 && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_AOM_DECODER=$(shell ${PKG_CONFIG} --exists aom && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_AOM_ENCODER=$(shell ${PKG_CONFIG} --exists aom && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_DAV1D=$(shell ${PKG_CONFIG} --exists dav1d && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_SvtEnc=$(shell ${PKG_CONFIG} --exists SvtAv1Enc && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_OpenH264_DECODER=$(shell ${PKG_CONFIG} --exists openh264 && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_X264=$(shell ${PKG_CONFIG} --exists x264 && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_FFMPEG_DECODER=$(shell ${PKG_CONFIG} --exists libavcodec libavformat libavutil && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_JPEG_DECODER=$(shell ${PKG_CONFIG} --exists libjpeg && echo ON || echo OFF))
	$(eval LIBHEIF_CONFIG := $(LIBHEIF_CONFIG) -DWITH_JPEG_ENCODER=$(shell ${PKG_CONFIG} --exists libjpeg && echo ON || echo OFF))
	@echo "libheif configuration: $(LIBHEIF_CONFIG)"

# Check for Chromaprint dependencies
.PHONY: chromaprint-dep
chromaprint-dep:
	$(eval BUILD_FLAGS := $(BUILD_FLAGS) $(shell PKG_CONFIG_PATH="$(shell realpath ${PREFIX})/lib/pkgconfig:$$PKG_CONFIG_PATH" $(PKG_CONFIG) --exists libchromaprint && echo "--tags chromaprint"))
