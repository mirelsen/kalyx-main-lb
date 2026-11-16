#!/usr/bin/env bash
set -euo pipefail

# Build a musl-compatible FFmpeg for Kalyx LB (Alpine runtime).
# This script runs the build in an Alpine Docker container so the output
# binaries in ./bin are compatible with the LB agent container.
#
# Output:
#   ./bin/ffmpeg
#   ./bin/ffprobe
#
# Usage:
#   chmod +x scripts/build-ffmpeg-custom-alpine.sh
#   ./scripts/build-ffmpeg-custom-alpine.sh
#
# Optional env:
#   FFMPEG_VERSION=n7.1.1
#   JOBS=8

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
FFMPEG_VERSION="${FFMPEG_VERSION:-n7.1.1}"
JOBS="${JOBS:-$(nproc 2>/dev/null || echo 4)}"

if ! command -v docker >/dev/null 2>&1; then
  echo "docker is required"
  exit 1
fi

mkdir -p "${ROOT_DIR}/bin"

docker run --rm \
  -e FFMPEG_VERSION="${FFMPEG_VERSION}" \
  -e JOBS="${JOBS}" \
  -v "${ROOT_DIR}:/work" \
  -w /work \
  alpine:3.20 sh -lc '
    set -euo pipefail
    apk add --no-cache \
      bash \
      build-base \
      yasm \
      nasm \
      pkgconf \
      git \
      curl \
      ca-certificates \
      openssl-dev \
      zlib-dev \
      freetype-dev \
      fontconfig-dev \
      fribidi-dev

    rm -rf /tmp/ffmpeg-src /tmp/ffmpeg-prefix
    git clone --depth 1 --branch "${FFMPEG_VERSION}" https://github.com/FFmpeg/FFmpeg.git /tmp/ffmpeg-src

    cd /tmp/ffmpeg-src
    ./configure \
      --prefix=/tmp/ffmpeg-prefix \
      --disable-debug \
      --disable-doc \
      --disable-ffplay \
      --enable-ffmpeg \
      --enable-ffprobe \
      --enable-openssl \
      --enable-network \
      --enable-demuxer=lavfi \
      --enable-avdevice \
      --enable-indev=lavfi \
      --disable-everything \
      --enable-protocol=file \
      --enable-protocol=http \
      --enable-protocol=https \
      --enable-protocol=tcp \
      --enable-protocol=tls \
      --enable-protocol=crypto \
      --enable-protocol=pipe \
      --enable-demuxer=hls \
      --enable-demuxer=image2 \
      --enable-demuxer=mpegts \
      --enable-demuxer=mov \
      --enable-demuxer=matroska \
      --enable-demuxer=flv \
      --enable-muxer=segment \
      --enable-muxer=mpegts \
      --enable-muxer=hls \
      --enable-muxer=null \
      --enable-encoder=mpeg2video \
      --enable-encoder=mp2 \
      --enable-filter=drawtext \
      --enable-filter=format \
      --enable-filter=scale \
      --enable-filter=color \
      --enable-filter=anullsrc \
      --enable-libfreetype \
      --enable-libfontconfig \
      --enable-libfribidi \
      --enable-parser=aac \
      --enable-parser=h264 \
      --enable-parser=hevc \
      --enable-parser=mpegvideo \
      --enable-parser=mpeg4video \
      --enable-parser=mpegaudio \
      --enable-bsf=h264_mp4toannexb \
      --enable-bsf=hevc_mp4toannexb \
      --enable-bsf=aac_adtstoasc \
      --enable-decoder=aac \
      --enable-decoder=ppm \
      --enable-decoder=h264 \
      --enable-decoder=hevc \
      --enable-decoder=mpeg1video \
      --enable-decoder=mpeg2video \
      --enable-decoder=mp2 \
      --enable-decoder=mp3 \
      --enable-decoder=ac3 \
      --enable-decoder=eac3 \
      --enable-decoder=opus \
      --enable-decoder=vorbis

    make -j"${JOBS}"
    make install

    cp -f /tmp/ffmpeg-prefix/bin/ffmpeg /work/bin/ffmpeg
    cp -f /tmp/ffmpeg-prefix/bin/ffprobe /work/bin/ffprobe
    chmod +x /work/bin/ffmpeg /work/bin/ffprobe
  '

echo "Build complete (musl/alpine compatible):"
echo "  ${ROOT_DIR}/bin/ffmpeg"
echo "  ${ROOT_DIR}/bin/ffprobe"
echo
echo "Quick check:"
echo "  ./bin/ffmpeg -version | head -n 2"
