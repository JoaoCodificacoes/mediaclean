#!/bin/sh
# Makes the spike's sample files in DIR: a 12 MP phone-like JPEG with GPS tags,
# a 5 MB clip, a 25 MB clip, a 200 MB clip, and a hostile file. Needs ffmpeg, exiftool.
set -eu
dir=${1:?usage: make-inputs.sh DIR}
mkdir -p "$dir"
ffmpeg -hide_banner -loglevel error -f lavfi -i "mandelbrot=size=4032x3024" -frames:v 1 -q:v 2 -y "$dir/phone.jpg"
exiftool -overwrite_original -q -Make=Apple -Model="iPhone 14" -GPSLatitude=51.5 -GPSLatitudeRef=N \
  -GPSLongitude=0.12 -GPSLongitudeRef=W -DateTimeOriginal="2024:05:01 10:00:00" -Software="17.4" "$dir/phone.jpg"
ffmpeg -hide_banner -loglevel error -f lavfi -i testsrc2=size=1280x720:rate=30 -f lavfi -i sine=frequency=440 \
  -t 4 -c:v libx264 -b:v 8000k -c:a aac -b:a 128k -movflags +faststart -y "$dir/clip5.mp4"
ffmpeg -hide_banner -loglevel error -f lavfi -i testsrc2=size=1280x720:rate=30 -f lavfi -i sine=frequency=440 \
  -t 50 -c:v libx264 -b:v 3900k -c:a aac -b:a 128k -movflags +faststart -y "$dir/clip25.mp4"
ffmpeg -hide_banner -loglevel error -f lavfi -i testsrc2=size=1920x1080:rate=30 -f lavfi -i sine=frequency=440 \
  -t 300 -c:v libx264 -b:v 5300k -c:a aac -b:a 128k -movflags +faststart -y "$dir/big200.mp4"
(printf '\377\330\377\340'; head -c 4000000 /dev/urandom) > "$dir/hostile.jpg"
ls -l "$dir"
