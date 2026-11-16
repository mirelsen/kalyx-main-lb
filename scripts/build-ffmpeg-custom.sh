#!/usr/bin/env bash
set -euo pipefail

# Build a lean FFmpeg for Kalyx/Xtream-style live copy + HLS segmenting.
#
# What this build targets:
# - HTTP/HTTPS input (including m3u8)
# - stream copy for video/audio/subtitle
# - segment muxer -> mpegts + m3u8 list
# - progress over HTTP
#
# Output:
# - ./bin/ffmpeg
# - ./bin/ffprobe
#
# Usage:
#   chmod +x scripts/build-ffmpeg-custom.sh
#   ./scripts/build-ffmpeg-custom.sh
#
# Optional env overrides:
#   FFMPEG_VERSION=n7.1.1
#   BUILD_ROOT=/tmp/kalyx-ffmpeg-build
#   JOBS=8

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
FFMPEG_VERSION="${FFMPEG_VERSION:-n7.1.1}"
BUILD_ROOT="${BUILD_ROOT:-/tmp/kalyx-ffmpeg-build}"
SRC_DIR="${BUILD_ROOT}/ffmpeg-src"
PREFIX_DIR="${BUILD_ROOT}/ffmpeg-prefix"
JOBS="${JOBS:-$(nproc 2>/dev/null || echo 4)}"

echo "[1/7] Preparing build directories..."
rm -rf "${SRC_DIR}" "${PREFIX_DIR}"
mkdir -p "${BUILD_ROOT}" "${PREFIX_DIR}"

if command -v apt-get >/dev/null 2>&1; then
  echo "[2/7] Installing build dependencies (apt)..."
  sudo apt-get update
  sudo apt-get install -y \
    build-essential \
    pkg-config \
    yasm \
    nasm \
    git \
    curl \
    ca-certificates \
    libssl-dev \
    zlib1g-dev \
    libfreetype6-dev \
    libfontconfig1-dev \
    libfribidi-dev
else
  echo "Unsupported package manager. Install deps manually and re-run."
  exit 1
fi

echo "[3/7] Cloning FFmpeg ${FFMPEG_VERSION}..."
git clone --depth 1 --branch "${FFMPEG_VERSION}" https://github.com/FFmpeg/FFmpeg.git "${SRC_DIR}"

cd "${SRC_DIR}"

echo "[4/7] Configuring minimal feature set..."
./configure \
  --prefix="${PREFIX_DIR}" \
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

echo "[5/7] Building (jobs=${JOBS})..."
make -j"${JOBS}"

echo "[6/7] Installing to local prefix..."
make install

echo "[7/7] Exporting binaries to repo bin/..."
mkdir -p "${ROOT_DIR}/bin"
cp -f "${PREFIX_DIR}/bin/ffmpeg" "${ROOT_DIR}/bin/ffmpeg"
cp -f "${PREFIX_DIR}/bin/ffprobe" "${ROOT_DIR}/bin/ffprobe"
chmod +x "${ROOT_DIR}/bin/ffmpeg" "${ROOT_DIR}/bin/ffprobe"

echo
echo "Build done."
echo "Binaries:"
echo "  ${ROOT_DIR}/bin/ffmpeg"
echo "  ${ROOT_DIR}/bin/ffprobe"
echo
echo "Quick check:"
echo "  ${ROOT_DIR}/bin/ffmpeg -version | head -n 2"
echo "  ${ROOT_DIR}/bin/ffmpeg -protocols | sed -n '1,120p'"
