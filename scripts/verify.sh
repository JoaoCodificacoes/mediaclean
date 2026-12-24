#!/usr/bin/env bash
# One entry point for the clean package's proof gates.
#
#   scripts/verify.sh quick             go vet, gofmt, race tests, gate self-test (no network)
#   scripts/verify.sh gates             gate self-test only: bad outputs must fail
#   scripts/verify.sh planted           generated files with a canary in every field (needs ffmpeg, exiftool, Pillow)
#   scripts/verify.sh corpus [format]   clean every file in $MEDIACLEAN_CORPUS and run the gates
#   scripts/verify.sh ooxml             OOXML loss and second-clean gates: on $MEDIACLEAN_CORPUS if set,
#                                       otherwise their selftests (no corpus needed)
#
# MEDIACLEAN_CORPUS is a local directory of real files (never committed). Each
# subdirectory is one format family: ffmpeg-samples/v02, exiftool-src/..., etc.
# A file the cleaner refuses (exit 2) is listed as a refusal, not a pass.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"
cmd="${1:-quick}"

run_quick() {
  test -z "$(gofmt -l .)" || { gofmt -l .; echo "gofmt: files need formatting"; exit 1; }
  go vet ./...
  go test -race -count=1 ./...
  go test -count=1 -run '^TestAttacks$' ./clean
  run_gates
}

run_gates() {
  python3 -I scripts/gates/selftest.py
  python3 -I scripts/gates/mutate.py --check
  python3 -I scripts/gates/torrent.py --selftest
  python3 -I scripts/gates/tar.py --selftest
  python3 -I scripts/gates/gzip.py --selftest
  python3 -I scripts/gates/xml.py --selftest
  python3 -I scripts/gates/oxloss_gate.py --selftest
  python3 -I scripts/gates/css.py --selftest
  python3 -I scripts/gates/zip.py --selftest
  python3 -I scripts/gates/pdf_corpus.py --selftest
  python3 -I scripts/gates/jp2_pixels.py --selftest
  python3 -I scripts/gates/jxl_pixels.py --selftest
  python3 -I scripts/gates/ooxml_lost.py --selftest
}

run_ooxml() {
  TMP_BIN="$(mktemp -d)"
  trap 'rm -rf "$TMP_BIN"' EXIT
  go build -o "$TMP_BIN/mediaclean" ./cmd/mediaclean
  if [ -n "${MEDIACLEAN_CORPUS:-}" ] && [ -d "$MEDIACLEAN_CORPUS" ]; then
    python3 -I scripts/gates/ooxml_lost.py run "$MEDIACLEAN_CORPUS" "$TMP_BIN/mediaclean"
    python3 -I scripts/gates/ooxml_twice.py run "$MEDIACLEAN_CORPUS" "$TMP_BIN/mediaclean"
  else
    python3 -I scripts/gates/ooxml_lost.py --selftest
    python3 -I scripts/gates/ooxml_twice.py selftest "$TMP_BIN/mediaclean"
  fi
}

run_planted() {
  TMP_BIN="$(mktemp -d)"
  trap 'rm -rf "$TMP_BIN"' EXIT
  go build -o "$TMP_BIN/mediaclean" ./cmd/mediaclean
  python3 -I scripts/gates/planted.py "$TMP_BIN/mediaclean"
}

run_corpus() {
  local filter="${1:-}"
  : "${MEDIACLEAN_CORPUS:?set MEDIACLEAN_CORPUS to a local corpus directory}"
  TMP_BIN="$(mktemp -d)"
  trap 'rm -rf "$TMP_BIN"' EXIT
  go build -o "$TMP_BIN/mediaclean" ./cmd/mediaclean
  python3 -I scripts/gates/corpus.py "$MEDIACLEAN_CORPUS" "$TMP_BIN/mediaclean" "$filter"
  run_ooxml
}

case "$cmd" in
  quick) run_quick ;;
  gates) run_gates ;;
  planted) run_planted ;;
  corpus) run_corpus "${2:-}" ;;
  ooxml) run_ooxml ;;
  *) echo "usage: scripts/verify.sh quick|gates|planted|corpus [format]|ooxml"; exit 1 ;;
esac
