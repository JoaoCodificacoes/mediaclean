#!/bin/sh
# Regenerates the MP4 fixtures that carry metadata or a rotation matrix. Needs ffmpeg
# with libx264 and the native aac encoder. The clips are synthetic (test pattern and a
# sine tone), so no real footage is involved. -bitexact keeps the bytes reproducible.
# Usage: sh scripts/make-fixtures.sh   (run from web/)
set -eu
out="$(cd "$(dirname "$0")/.." && pwd)/test-fixtures"

# Title, comment, GPS position and creation date written into the file as canaries:
# the metadata test checks that none of these strings survive the rewrite.
ffmpeg -v error -y -f lavfi -i testsrc=size=320x240:rate=25 -f lavfi -i sine=frequency=440:sample_rate=48000 \
  -t 2 -c:v libx264 -pix_fmt yuv420p -preset veryfast -b:v 300k -c:a aac -b:a 96k -shortest \
  -fflags +bitexact -flags:v +bitexact -flags:a +bitexact \
  -metadata title=CanaryTitle7f3a -metadata comment=CanaryComment9d1e \
  -metadata location="+51.5007-000.1246+011.0/" -metadata creation_time=2019-05-04T12:00:00Z \
  -movflags +faststart+use_metadata_tags \
  -f mp4 "$out/gps-title-aac-2s.mp4"

# A phone-style rotation: the picture is stored sideways and the track carries a
# rotation matrix, so the rewrite must keep the matrix for it to display upright.
# The rotation is set on the input of a stream copy, which the MP4 muxer writes as the track matrix.
ffmpeg -v error -y -f lavfi -i testsrc=size=320x240:rate=25 -f lavfi -i sine=frequency=440:sample_rate=48000 \
  -t 2 -c:v libx264 -pix_fmt yuv420p -preset veryfast -b:v 300k -c:a aac -b:a 96k -shortest \
  -fflags +bitexact -flags:v +bitexact -flags:a +bitexact -movflags +faststart \
  -f mp4 "$out/.plain-aac-2s.tmp.mp4"
ffmpeg -v error -y -display_rotation 90 -i "$out/.plain-aac-2s.tmp.mp4" -c copy \
  -fflags +bitexact -flags:v +bitexact -flags:a +bitexact -movflags +faststart \
  -f mp4 "$out/rotated-aac-2s.mp4"
rm -f "$out/.plain-aac-2s.tmp.mp4"
