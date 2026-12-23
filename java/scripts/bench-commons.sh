#!/usr/bin/env bash
# Benchmark: MediaClean (in-process) against Apache Commons Imaging 1.0.0-alpha6.
#
# Usage: scripts/bench-commons.sh INPUT_DIR > results.tsv
#
# INPUT_DIR holds the files from scripts/make-bench-inputs.py. Each tool runs in its
# own JVM per file, so the first call is a real first call. Prints one TSV line per
# run: tool, file, first call CPU ms, warm median CPU ms, warm min CPU ms, output
# bytes, and the planted markers left in the output. Needs a built target/ (mvn
# test-compile) and the test-scope dependency class path in target/deps.txt.
set -euo pipefail
cd "$(dirname "$0")/.."
input="$1"
cp="target/test-classes:target/classes:$(cat target/deps.txt)"
printf 'tool\tfile\tfirst_ms\twarm_median_ms\twarm_min_ms\tout_bytes\tplanted_left\n'
for f in "$input"/*.jpg "$input"/*.png "$input"/*.gif; do
  case "$f" in
    *1500k*) reps=15 ;;
    *5m*) reps=9 ;;
    *) reps=5 ;;
  esac
  for tool in mediaclean commons; do
    java -Xmx2g -cp "$cp" io.github.joaocodificacoes.mediaclean.bench.CommonsComparison "$tool" "$f" "$reps" \
      2> >(grep -v 'Picked up' >&2)
  done
done
