# Java package: spike, decision and gates

Date: 2026-12-23 (UTC). Branch `family/java`. Scope: the Java half of the v0.8 plan
(`docs/PLAN.md`, "Java package"). PSD is not part of this branch.

## Decision

**The in-process WebAssembly build is not good enough. The Java package calls a
small HTTP service (`cmd/mediaclean-serve`, same Go code, same record format) instead.**

Threshold, set before the runs: a phone-class JPEG (about 1.5 MB, 12 MP) must take
at most 200 ms warm (median, one instance, in-process), cold start at most 1 s,
and a 200 MB file must be cleaned with repeated calls on one instance without
exhausting a 1 GB heap.

| Requirement | Chicory, build-time compiled (AOT) | Result |
|---|---|---|
| Phone JPEG, warm median | 342 ms on a quiet machine; 1036 ms under load | fails (200 ms) |
| Phone JPEG, cold (new JVM, parse + instance + first call) | 856 ms | passes |
| 200 MB file, one call, default heap | 1.7 s total; first call 1.2 s | passes |
| 200 MB file, repeated calls, 1 GB heap | 1 GB heap runs out; repeated calls on the default heap trap on memory growth | fails |
| Concurrency | 8 threads: no throughput gain on 4 vCPU (32 phone calls: 14.1 s; 1 thread: 5.7 s for 16) | fails |
| Timeout | the thread stops within 16 ms of the interrupt | passes |
| Hostile file, then a good one | good file byte-identical to the native output | passes |

The gap to native is the main cost. Warm, the JPEG path takes about 40 times the
native time, in paired runs under the same load (native 26.6 ms, WebAssembly
1036 ms; earlier quiet runs 8 ms and 342 ms). Turning off the Go garbage collector
did not change it (363 ms), so the cost is computation in WebAssembly, not
allocation.

The fallback serves every format from one code path. Its output is the native
output by construction, and the gates below check that on real files.

## Spike numbers

Environment: 4 vCPU shared machine, 15 GB RAM, JDK 21.0.13, Go 1.27.5 (module
`go 1.26.0`), Chicory 1.7.5 (latest release on Maven Central when checked). The
machine's load average was 5 to 20 during the runs, so absolute numbers vary by
about 3 times. Ratios between paired runs are stable.

Inputs (`java/spike/scripts/make-inputs.sh`): `phone.jpg` 1.48 MB, 4032x3024,
with Apple and GPS tags, generated; `clip5.mp4` 4.8 MB, generated; `clip25.mp4`
25.2 MB, generated; `big200.mp4` 202 MB, generated (the copy in the sample
directory, not committed); `hostile.jpg`, a JPEG header followed by random bytes.

Native command (`mediaclean --json`, process per call, median of 5 or 10):

| File | Wall time | Peak RSS |
|---|---|---|
| phone.jpg | 8.0 ms (26.6 ms under load) | 15 MB |
| clip5.mp4 | 19.4 ms (41.5 ms under load) | 20 MB |
| clip25.mp4 | 77.1 ms | 58 MB |
| big200.mp4 | 455 ms | 603 MB |

WebAssembly, `GOOS=wasip1 GOARCH=wasm`, `-buildmode=c-shared -ldflags="-s -w"`, module
4.4 MB, Chicory 1.7.5, one instance, a minimal WASI host (no arguments, no
environment, no files, a call counter in place of a clock, zero random bytes,
stdout and stderr discarded):

| Engine | Cold start (new JVM) | Warm, phone.jpg | Warm, clip5 | Warm, clip25 |
|---|---|---|---|---|
| Interpreter | 8.1 s (parse 1.5, instance 0.5, first call 6.1) | 12.8 s | not run | not run |
| Runtime compiler | 5.2 s (compile in parse 4.8) | 334 ms | 59 ms | 145 ms |
| Build-time compiled (AOT) | 0.86 s (parse 0.31, instance 0.18, first call 0.37) | 342 ms | 379 to 892 ms (load 5 to 20) | 158 ms |

Peak heap for the AOT cold start: 57 MB for the photo, 224 MB for clip25.
The runtime compiler needs up to 1.1 GB of heap during compilation.

Concurrency (AOT, one instance per thread, 4 vCPU):

| Threads | Calls | Total | Median per call |
|---|---|---|---|
| 1 | 16 phone | 5.7 s | 353 ms |
| 8 | 32 phone | 14.1 s | 3724 ms |
| 1 | 8 clip5 | 0.8 s | 99 ms |
| 8 | 16 clip5 | 1.2 s | 605 ms |

Memory: a 200 MB file ran with the default JVM heap (about 1.5 GB peak). With
`-Xmx1g` it failed with out-of-memory during the copy. Warm repeated calls on one
instance ran out of memory and trapped; the instance must be discarded after a trap.
With `-Xmx256m` the photo and the 25 MB clip both succeed.

Output check: the WebAssembly output of phone.jpg is byte-identical to the native
output.

### Fallback service (`cmd/mediaclean-serve`)

Same machine, same load window as the paired runs, via a local HTTP call (Python client):

| File | Concurrency | Median per call |
|---|---|---|
| phone.jpg | 1 | 35 ms |
| phone.jpg | 8 | 119 ms |
| clip5.mp4 | 1 | 47 ms |
| clip5.mp4 | 8 | 219 ms |
| clip25.mp4 | 1 | 154 ms |
| clip25.mp4 | 8 | 575 ms |
| big200.mp4 | 1 | 861 ms (2 calls) |

`timeout_ms=1` on the 200 MB file returns HTTP 504 with the timeout record. A
client limit lower than the file size returns 413. A hostile file followed by a
good one returns 422, then 200 with the same output as the CLI.

## Package

Location: `java/` (Maven, `io.github.joaocodificacoes:mediaclean:0.1.0-SNAPSHOT`).
Java 17, JUnit 5.11.4 (test only), maven-compiler 3.13.0, maven-surefire 3.5.2,
maven-jar 3.4.2. No runtime dependencies. Compiled with `-Xlint:all -Werror`.

- `MediaClean` (thread-safe; `clean`, `inspect`; `maxConcurrent` bound with an
  acquire timeout), `Options` (immutable builder), `Report` and `Finding`
  (immutable; `Finding.toString` omits the value), `Result`, typed exceptions:
  `UnsupportedFormatException`, `MalformedFileException`, `EncryptedFileException`,
  `LimitExceededException` (under `FileRefusedException`), `CleaningTimeoutException`,
  `ServiceUnavailableException`, all under `MediaCleanException`.
- The client never reads files, and the service never writes them. The service
  recovers panics per request and never logs bodies.
- Formats are never listed in Java. The service reports the format name; a new
  format needs no Java change. `FormatListTest` fails if any format name from
  `clean/clean.go` appears as a literal in the Java sources, and
  `unknownFormatNameIsPassedThrough` checks a name the Java side has never seen.
- Limits: the client refuses an input over `maxInputBytes` before sending. Limits
  from the client only lower the service's values.
- Javadoc: `javadoc -Xdoclint:all` reports no errors. The warnings are missing
  `@return` and `@param` tags on the option accessors.

Record format: `internal/wire/wire.go` (little-endian; status; data; findings).
Status values: 0 ok, 1 unsupported, 2 malformed, 3 encrypted, 4 limit, 5 internal,
6 timeout. HTTP status codes follow the record: 200, 415, 422, 413, 504, 500.

## Gates

Command (after `go build -o java/spike/build/mediaclean-native ./cmd/mediaclean`
and `go build -o java/spike/build/mediaclean-serve ./cmd/mediaclean-serve`, and
`mediaclean-serve -addr 127.0.0.1:8081` running):

```sh
cd java && mvn verify
python3 scripts/gate_cli.py --cli spike/build/mediaclean-native \
  --service http://127.0.0.1:8081 --test-classes target/test-classes \
  --classes target/classes --work gate-work FILES...
```

`scripts/gate_cli.py` runs the CLI on a copy with `--json`, runs the Java client
on the same bytes, then checks: cleaned bytes identical, reports equal (format,
removed and kept findings with kind, location and count; values off, as in the
default), and a refusal maps to the same exception class as the CLI's error text.

| Set | Files | Byte-identical and report-equal | Refused, same class | Failed |
|---|---|---|---|---|
| `adv/in` sample inputs plus phone, clip5, clip25, hostile | 25 | 23 | 2 | 0 |
| Corpus (`corpus/`, 288 files, 190 MB) | 288 | 134 | 154 | 0 |

Corpus refusals by class (CLI): 138 unsupported format, 16 malformed file.

Unit tests: `mvn verify` runs 23 tests (record decoding and its bounds, client
query parameters, refusal mapping, timeout, unreachable service, bounded
concurrency, oversized input without a request, option validation, format list).
Go tests: `go test ./cmd/mediaclean-serve` (6 tests: refusal record and HTTP status,
inspect with empty data, client cannot raise limits, oversized input, budget).

## Not checked

- The container image was not built: no Docker in this session. `java/container/Dockerfile`
  is written but unverified. Base images are not pinned by digest.
- The service's memory on the 200 MB file (its RSS under `GOMEMLIMIT=1GiB`) was not measured.
- Sustained load over minutes, and a service restart under load, were not run.
- Real device photos (HEIC, camera JPEG) and real videos were not used: the photo and the clips are generated. The corpus is public files, not device originals.
- The gates compare with the native CLI, not with exiftool or mat2 on the Java output. The
  Java path adds no processing, so the format gates of the Go family apply to it.
- The WebAssembly module is not shipped and has no gate. It is buildable with
  `java/spike/scripts/build-wasm.sh`.
- Javadoc was run with the JDK tool, not through `maven-javadoc-plugin` (not pinned yet).

## Proposed CI and release steps (not done; for the owner)

1. CI job `go`: `go vet ./...`, `go test ./cmd/... ./internal/...`.
2. CI job `java`: `cd java && mvn -B verify` on JDK 17 and 21.
3. CI job `gate`: build the native CLI and the service, run `scripts/gate_cli.py` on
   the public corpus cache (the corpus is downloaded, not committed).
4. CI job `image`: build `java/container/Dockerfile`, scan it, and run the gate
   against the container. Pin the base images by digest first.
5. Release: `mvn -B package`, attach `target/mediaclean-<version>.jar` and the
   container image to the GitHub Release. Maven Central needs the owner's
   account and signing key. Neither the release nor a registry push was done.

## Licences

`java/NOTICE` lists the components: no runtime dependencies in the jar; JUnit
(EPL-2.0, test only); `golang.org/x/image` v0.42.0 (BSD-3-Clause) in the service
image, with its LICENSE copied into the image; Chicory 1.7.5 (Apache-2.0), spike
only, not shipped.

## Reproduce the spike

```sh
java/spike/scripts/make-inputs.sh INPUTS_DIR      # needs ffmpeg and exiftool
java/spike/scripts/build-wasm.sh                  # wasm, native CLI and service under java/spike
cd java/spike
mvn -q -B package
mvn -q -B dependency:copy-dependencies -DoutputDirectory=lib
java -cp "target/classes:lib/*" spike.Bench cold src/main/resources/mediaclean.wasm 1 INPUTS_DIR/phone.jpg
java -Daot=true -cp "target/classes:lib/*" spike.Bench warm src/main/resources/mediaclean.wasm 1 INPUTS_DIR/phone.jpg x 10
python3 scripts/native.py build/mediaclean-native INPUTS_DIR/phone.jpg 10
python3 scripts/svc_bench.py http://127.0.0.1:8080 INPUTS_DIR/phone.jpg 8 16
```

The `Bench` modes are `cold`, `warm`, `conc`, `timeout` and `hostile`; the 4th
argument of each is the flags string (`x` for none, `h` for hidden content).
Use `-Daot=true` with the build-time compiled module.
