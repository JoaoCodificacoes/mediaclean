# Java package: in-process WebAssembly cleaner

Date: 2026-12-23 (UTC). Scope: the Java package of `docs/PLAN.md`. Speed, memory and the
288-file comparison were measured with the formats of that date's morning; formats added
later (TAR, XML, JPEG 2000, JPEG XL, AVI and others) have not been measured in Java.

## Decision

**The Java package runs the cleaner in-process.** Java users add one dependency and
call it. The cleaner is the Go code built to WebAssembly by Maven, and Chicory compiles
that module to bytecode at build time. An HTTP client (`MediaClean.connect(URI)`) remains
as a separate option for cleaning in another process.

An early spike used an HTTP service, because the first in-process build took 342 ms for a
12 MP photo. A library that needs a service was not acceptable, so the in-process build
became the default and its slow parts were fixed (see "JPEG speed").

## Results at a glance

| Requirement | Result |
|---|---|
| One dependency, in-process, no native library or process | `com.dylibso.chicory:runtime` and its `wasm` part are the only transitive dependencies |
| Cold start: `MediaClean.create()` | about 1 s on a quiet machine, 1 to 3 s under load (module load and first instance) |
| First clean of a 1.5 MB, 12 MP JPEG (new JVM, CPU time) | 295 ms (includes instance creation) |
| Warm 1.5 MB JPEG, CPU time, median | 4.4 ms (min 4.1) in the last run; 5.5 to 8 ms on a quiet run earlier |
| Warm JPEG 5 MB and 25 MB, median | 15.3 ms and 45.7 ms (Commons 17.1 and 83.5 in the same run) |
| Warm 1.5 MB PNG (generated), median | 3.8 to 5.9 ms |
| Byte identity with the native CLI | corpus 288 files and 21 samples: all cleaned outputs identical (gate section) |
| Sustained load, 8 threads, 60 s | 1155 results, 0 mismatched, 0 failed at `-Xmx1g` |
| Tests | all pass (`mvn verify` on JDK 17 and JDK 21) |

Warm timings are thread CPU time from `ThreadMXBean`, with the machine shared and
its load between 5 and 28 during the session. Ratios between paired runs held; absolute
values moved by about 3 times. The numbers are not from a quiet, dedicated machine.

## JPEG speed: what was slow and what changed

The warm JPEG path was 341 ms (1.5 MB, 12 MP). Each step below is a separate commit.

| Step | Warm median (CPU) | Cause and change |
|---|---|---|
| Before | 341 ms | the entropy scan ran in HotSpot's interpreter: `cleanJPEG` with the scan inlined was over 8000 bytes of bytecode, the JIT limit |
| `hot-path: keep the JPEG scan loop out of the interpreter` | 19 to 21 ms | `jpegScanEnd` marked `noinline`, so the function stays small enough to compile |
| `hot-path: skip eight bytes at a time in the JPEG entropy scan` | 17 ms | `bytes.IndexByte` is a byte loop in WebAssembly, and each byte is a Chicory memory call; `nextFF` tests eight bytes per load |
| `Raise the GC threshold in the cleaner module` | 5.5 to 8 ms (min 4.3) | the collector ran several times per photo; GOGC 400 set on the first call, bounded by the instance memory cap |
| `hot-path: search JPEG entropy scans on the host, checked in Go` | 4.4 ms at 1.5 MB; 42 ms at 25 MB (was 67 ms, same window) | `mediaclean.scan_ff`: the host reads the module memory in 64 KiB chunks and finds the next candidate 0xFF eight bytes at a time; Go checks each answer and falls back to its own scan |

Profile after the first two steps, sampled with JFR and named from the wasm name section:
the scan was about 27 percent and the collector about 15 percent of the samples. The
input copy into module memory and the output copy out cost under 1 ms together, so copies
were not the problem. The earlier per-call copy count was not the cost.

Commons Imaging on the same file: 4.1 to 5.4 ms. So at 1.5 MB the two are level. See the
benchmark below.

Scan on the host. The scan still read the entropy data one 8-byte word per Chicory memory
call. The `scan_ff` import moves the search to Java, which reads the module's memory directly.
The Go code keeps its own scan for every other build and as the reference: a golden file of
2017 vectors (`clean/testdata/scan_ff_vectors.txt`, adversarial cases and seeded random
buffers) is checked by both the Go and the Java tests at six chunk sizes. The Go side also
checks each answer (in range, and a candidate byte at the offset) and falls back when it is
wrong. At 1.5 MB the gain is inside the noise on this loaded machine (median 7.4 to 4.4 ms in one
run, 13.4 to 7.2 in another, minimum about the same); at 25 MB it is clear in two runs
(67 to 42 ms and 54 to 46 ms medians). The 288-file corpus gives identical output.

PNG: 13.8 ms before, 3.8 ms after the host CRC-32 import (`mediaclean.crc32`, computed with
`java.util.zip.CRC32`). About 80 percent of the PNG time had been the software CRC table loop.

Hot-function check: `HotMethodSizeTest` (in `mvn verify`) reads the bytecode size of the
named hot Go functions (`clean.nextFF`, `clean.jpegScanEnd`, `clean.readMarker`) and fails
when one is over 8000 bytes, when it is missing, or when it is renamed. Other large
functions (for example `cleanPNG`, `cleanWebP`, `cleanAIFF`) are over the limit too; none
was hot in the profiles, so they are not on the list.

## Benchmark against Apache Commons Imaging

Test scope only (`commons-imaging` 1.0.0-alpha6, Apache-2.0, never a runtime dependency).
`scripts/bench-commons.sh INPUT_DIR` runs one tool per JVM on each file; `scripts/make-bench-inputs.py`
makes the inputs. Each JVM does one first call and then repeated warm calls; the numbers
are thread CPU time (ms) on the shared machine at load 12.

Commons: JPEG is its Exif, XMP and IPTC removers in sequence. Commons 1.0.0-alpha6 has no
PNG or GIF metadata writer, so its PNG and GIF removal is decode (`Imaging.getBufferedImage`)
followed by an ImageIO re-encode; that is the cost of a full decode and encode, and the output
pixels are not compared.

| Format | Size | MediaClean first | MediaClean warm median (min) | Commons first | Commons warm median (min) | Left by MediaClean | Left by Commons |
|---|---|---|---|---|---|---|---|
| JPEG | 1.5 MB | 295 | 13.1 (6.1) | 87 | 5.4 (4.2) | none | PLANT-COM (comment) |
| JPEG | 5 MB | 309 | 23.6 (14.0) | 106 | 19.3 (18.3) | none | PLANT-COM |
| JPEG | 25 MB | 442 | 66.6 (57.6) | 236 | 106.3 (97.6) | none | PLANT-COM |
| PNG | 1.5 MB | 263 | 5.9 (4.2) | 314 | 118.1 (99.8) | none | none |
| PNG | 5 MB | 264 | 18.0 (10.5) | 649 | 403.9 (315.3) | none | none |
| PNG | 25 MB | 380 | 61.5 (52.4) | 2370 | 2061.9 (1862.4) | none | none |
| GIF | 1.5 MB | 231 | 4.7 (4.0) | 679 | 332.6 (287.8) | none | none |
| GIF | 5 MB | 287 | 15.7 (12.5) | 1480 | 907.6 (841.7) | none | none |
| GIF | 25 MB | 361 | 47.3 (41.2) | 6220 | 5281.9 (4784.3) | none | none |

Planted markers: PLANT-EXIF (Exif ImageDescription), PLANT-XMP, PLANT-IPTC, PLANT-COM and
PLANT-TEXT (PNG tEXt). They were searched for in the output bytes. MediaClean left none of
them in any of the nine files. Commons' JPEG chain left the JPEG comment (its three
removers do not handle COM segments); its PNG and GIF re-encodes drop the text and comment
chunks because ImageIO does not copy them.

TIFF is not in the benchmark.

The table above was measured before the scan moved to the host. JPEG and PNG again after it, same
harness, both tools in the same window (nine repetitions; load about 15):

| File | MediaClean first (ms) | MediaClean median (min) | Commons first (ms) | Commons median (min) |
|---|---|---|---|---|
| JPEG 1.5 MB | 283 | 4.4 (4.1) | 72 | 5.2 (4.1) |
| JPEG 5 MB | 313 | 15.3 (7.9) | 88 | 17.1 (14.6) |
| JPEG 25 MB | 351 | 45.7 (35.9) | 184 | 83.5 (78.4) |
| PNG 5 MB (synthetic noise) | 268 | 16.7 (7.5) | 481 | 275.4 (269.2) |
| PNG 5.4 MB (real lossless image) | 317 | 37.1 (15.7) | 554 | 330.9 (321.9) |

The first call is slower for MediaClean because it builds the instance, and the first
`create()` in a JVM also loads the generated classes (about 0.9 s, once per JVM; later
instances take about 0.1 ms).

The benchmark's own PNG is a synthetic noise picture: it compresses poorly, so its decode is
cheap, and its 16.7 ms median is not comparable. A real lossless image (above) takes 37 ms
median and 16 ms minimum on this loaded machine. The PNG path was not changed in this round.

## Sizing

Peak heap for one clean in a fresh JVM (`SizingProbe`, instance cap 1 GiB so the cap does not
refuse the input; JPEG noise pictures):

| Input | Instance memory (wasm pages) | JVM heap peak |
|---|---|---|
| 1.4 MB | 6 MB | 44 MB |
| 4.8 MB | 13 MB | 52 MB |
| 23.8 MB | 53 MB | 155 MB |
| 95.3 MB | 196 MB | 494 MB (479 MB at a fixed 512m run) |
| 192.8 MB (MP4) | 391 MB | 866 MB |

Largest input that cleaned, at a fixed JVM heap (measured points):

| `-Xmx` | Largest measured input | Result |
|---|---|---|
| 512m | 95 MB JPEG passes (peak 479 MB); 193 MB MP4 fails with OutOfMemoryError in the probe | the library turns the out-of-memory into `LimitExceededException` |
| 1g | 193 MB MP4 passes (peak 866 MB) | the 256 MiB input ceiling needs about 1.1 GB by linear scaling (not measured) |
| 2g | 193 MB MP4 passes (peak 879 MB) | 256 MiB input expected to fit (not measured) |

The 25 MiB default input with two cleaners fits a 512 MB heap comfortably (155 MB peak per call).
The peak rose by about 40 MB after the module grew with the new formats; the 1.4 MB and 4.8 MB rows were not re-measured.
Eight threads sharing a pool need the heap for eight instances: see the stress run below.

## Stress: 8 threads, one shared cleaner, compared with the CLI

`StressRun` shares one `MediaClean` (pool of 8) among 8 threads for 60 s and compares every
result with the native CLI's output for the same file (phone.jpg, p.png, a.mp3, motion.jpg,
clip5.mp4).

| Heap | Results | Mismatched | Failed |
|---|---|---|---|
| `-Xmx512m` | 559 | 0 | 1: `LimitExceededException` (out-of-memory guard) |
| `-Xmx1g` | 1155 | 0 | 0 |

The failure is the intended outcome of a too-small heap: a call that cannot fit gets a typed
exception and the next call works. Size the heap for `poolSize` times the largest instance.

## Gates: byte identity with the native CLI (in-process)

`scripts/gate_cli.py` runs the native `mediaclean --json` on a copy and the in-process cleaner
(`CliGate`, with the CLI's limits) on the same bytes. The gate passes when the cleaned bytes are
identical, the reports are equal (format, removed and kept, kind, location, count), and a refusal
maps to the same exception class as the CLI's error text.

| Set | Files | Byte-identical, report equal | Refused, same class | Failed |
|---|---|---|---|---|
| `adv/in` sample inputs (AAC, AIFF, FLAC, M4A, MP3, WAV, MP4, MOV, SVG, BMP, GIF, JPEG, PNG, WebP) | 21 | 20 | 1 | 0 |
| Corpus (288 files, 190 MB) | 288 | 134 | 154 | 0 |

Corpus refusals by class: 138 unsupported format, 16 malformed file (as the CLI reports them).

## Package

Location: `java/`. Maven coordinate `io.github.joaocodificacoes:mediaclean:0.1.0-SNAPSHOT`.
Runtime dependency: `com.dylibso.chicory:runtime` 1.7.5 (Apache-2.0), with `wasm` 1.7.5
transitively. The build-time compiler plugin `chicory-compiler-maven-plugin` 1.7.5 turns the
module into classes during the build; the compiler is not needed at run time. Java 17 release,
compiled with `-Xlint:all -Werror`. Verified on JDK 17 and JDK 21.

A consumer project that depends only on the installed artifact (`mvn install` to a scratch
repository) resolves `mediaclean`, `runtime` and `wasm`, and its clean of phone.jpg is
byte-identical to the CLI's output.

Public API: `MediaClean` (`create()`, `builder()`, `connect(URI)`, `clean`, `inspect`, `close`),
`Options` (builder with hard ranges), `Report`, `Finding`, `Result`, and the exceptions.
`Formats.NAMES` lists the recognised formats; `FormatListTest` fails when it differs from the
list in `clean/clean.go`.

## Earlier measurements (kept for the record)

These were taken on the earlier WebAssembly build (before the
JPEG scan fix and the GC setting). They explain the 341 ms starting point.

### Spike measurements

Environment: 4 vCPU shared machine, 15 GB RAM, JDK 21.0.13, Go 1.27.5 (module
`go 1.26.0`), Chicory 1.7.5 (latest release on Maven Central when checked). The
machine's load average was 5 to 20 during the runs, so absolute numbers vary by
about 3 times. Ratios between paired runs are stable.

Inputs (`java/scripts/make-inputs.sh`): `phone.jpg` 1.48 MB, 4032x3024,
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

### Service numbers (`cmd/mediaclean-serve`, kept)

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


## Not checked

- The container image was not built: no Docker in this session. `java/container/Dockerfile`
  is unverified. Base images are not pinned by digest.
- Javadoc was not run through `maven-javadoc-plugin`.
- TIFF was not benchmarked.
- Real device photos and videos were not used: the photo and the clips are generated, and the
  corpus is public files.
- At 1.5 MB the JPEG warm median is level with Commons, not clearly faster.
- Output pixels of Commons' PNG and GIF re-encode were not compared.
- Nothing was published: no Maven Central, no tag, no release, no image push.

## Licences

See `java/NOTICE`. Shipped in the jar: Chicory runtime and wasm (Apache-2.0). Test only: JUnit
(EPL-2.0), commons-imaging (Apache-2.0). Service image: golang.org/x/image (BSD-3-Clause).

## Reproduce

```sh
cd java
mvn verify                                              # builds with Go, runs the tests
scripts/make-bench-inputs.py INPUTS_DIR                 # planted inputs (needs Pillow)
mvn -q dependency:build-classpath -Dmdep.outputFile=target/deps.txt
scripts/bench-commons.sh INPUTS_DIR > results.tsv       # benchmark, one JVM per run
java -Xmx512m -cp target/test-classes:target/classes:$(cat target/deps.txt) \
  io.github.joaocodificacoes.mediaclean.bench.StressRun 60 8 FILE:CLI_OUTPUT ...
python3 -I scripts/gate_cli.py --cli NATIVE_CLI --test-classes target/test-classes \
  --classes target/classes --deps target/deps.txt --work WORK FILES...
```

