# MediaClean for Java

Removes hidden data from files (GPS, device and author details, dates, edit
history, comments, embedded thumbnails) inside your JVM application. Add one
dependency and call it: the cleaner runs in-process, with no service, no native
library and no external process.

Measurements, sizing and the byte-identity gates are in
[docs/results/java.md](../docs/results/java.md).

## Requirements

- Java 17 or later. Tested on 17 and 21.
- Nothing else at run time. The jar carries the cleaner as compiled bytecode.
- To build from the repository you also need Go 1.27.5 or later (1.26
  gives every instance 37 MB of initial memory instead of 3.5 MB): Maven runs `go build`
  for the WebAssembly module, and Chicory compiles it to bytecode.

## Dependency

```xml
<dependency>
  <groupId>io.github.joaocodificacoes</groupId>
  <artifactId>mediaclean</artifactId>
  <version>0.5.1</version>
</dependency>
```

It is not on Maven Central yet. Download `mediaclean-0.5.1.jar` and `mediaclean-0.5.1.pom` from the
[release](https://github.com/JoaoCodificacoes/mediaclean/releases/tag/v0.5.1) and add them to your local
repository (or upload both to your company's repository manager):

```sh
mvn install:install-file -Dfile=mediaclean-0.5.1.jar -DpomFile=mediaclean-0.5.1.pom
```

The only transitive dependencies are `com.dylibso.chicory:runtime` and
`com.dylibso.chicory:wasm` (Apache-2.0).

## Usage

```java
import io.github.joaocodificacoes.mediaclean.*;
import java.nio.file.*;

public class Strip {
    public static void main(String[] args) throws Exception {
        byte[] photo = Files.readAllBytes(Path.of(args[0]));
        try (MediaClean cleaner = MediaClean.create()) {
            Result result = cleaner.clean(photo, Options.defaults());
            Files.write(Path.of(args[1]), result.data());
            result.report().removed().forEach(f -> System.out.println("removed " + f.kind() + " at " + f.location()));
        }
    }
}
```

`create()` is the default: it loads the cleaner once and keeps a pool of two
instances. Keep one `MediaClean` for the life of the application and share it between
threads. Close it when the application stops: `close()` releases its threads and memory.

`inspect(bytes, options)` returns only the report. `Report` and `Finding` are
immutable; `Finding.toString()` leaves out the removed value, which is private data.

Settings (all optional):

```java
MediaClean cleaner = MediaClean.builder()
        .poolSize(4)                                 // cleaners that run at once, 1 to 16, default 2
        .maxInstanceMemory(512L << 20)               // memory cap per cleaner, default 256 MiB
        .acquireTimeout(Duration.ofSeconds(5))       // wait for a free cleaner this long
        .build();

Options options = Options.builder()
        .timeout(Duration.ofSeconds(20))             // default 30 s; the work is stopped when it runs out
        .maxInputBytes(64L << 20)                    // default 25 MiB, hard ceiling 256 MiB
        .removeHiddenContent(true)                   // default false: comments, notes and tracked changes stay
        .build();
```

Out-of-range values are rejected when you build them, not at call time.

### HTTP service (separate option)

`MediaClean.connect(URI)` sends each file to a `mediaclean-serve` process instead.
Use it only when cleaning has to happen in another process. It returns the same
`Result`, `Report` and exceptions:

```java
try (MediaClean cleaner = MediaClean.connect(URI.create("http://mediaclean.internal:8080"))) {
    byte[] cleaned = cleaner.clean(upload, Options.defaults()).data();
}
```

### Spring-style wiring

```java
@Configuration
class MediaCleanConfig {
    @Bean(destroyMethod = "close")
    MediaClean mediaClean() {
        return MediaClean.create();
    }
}
```

## Errors

All failures extend `MediaCleanException` (unchecked). A refusal of the file extends
`FileRefusedException`:

| Exception | Meaning |
|---|---|
| `UnsupportedFormatException` | the bytes are not a format the cleaner handles |
| `MalformedFileException` | the file claims a format but its structure is broken |
| `EncryptedFileException` | the content is encrypted and cannot be checked |
| `LimitExceededException` | the input is over a limit, or the cleaner ran out of its memory cap |
| `CleaningTimeoutException` | the time budget ran out; the work was stopped |
| `CleanerBusyException` | every cleaner stayed busy for the acquire timeout |

Messages never contain file contents. A refusal leaves the cleaner usable for the next call.

`Formats.NAMES` lists the formats the cleaner recognises, with the names `Report.format()`
returns. Any other file is refused with `UnsupportedFormatException`.

## Memory and sizing

Each cleaner holds one WebAssembly instance. An instance's memory grows with the
file and is not returned until the instance is replaced: the library replaces it
after a trap, a timeout, a memory failure, or when it has grown past 75 % of its cap
or served 64 calls.

Measured peak heap for one clean in a fresh JVM (JPEG, noise pictures, see
docs/results/java.md):

| Input | Instance memory | JVM heap peak |
|---|---|---|
| 1.4 MB | 6 MB | 44 MB |
| 4.8 MB | 13 MB | 52 MB |
| 23.8 MB | 53 MB | 155 MB |
| 95.3 MB | 196 MB | 494 MB |
| 192.8 MB (MP4) | 391 MB | 866 MB |

With the defaults (two cleaners, 25 MiB input) a 512 MB heap is enough. Largest
input that fit in the measured runs: 95 MB at `-Xmx512m`, 193 MB at `-Xmx1g`. Eight
threads share a pool: size the heap for `poolSize` times the memory of the largest
input, and check with the load test in docs/results/java.md. A call that does not
fit gets `LimitExceededException`, not an `OutOfMemoryError`.

## Method size

The cleaner's Go code is compiled to Java bytecode at build time, and the JVM
refuses any method over 64 KB. So each Go function must fit one JVM method. The
build stops when one does not.

The limit is hit by large literal tables and by pulling in the big Unicode tables,
so in the Go code (not the tests):

- no `regexp`, and nothing else that loads `unicode.Categories` or `unicode.Scripts`;
- no large map literals. Write the table as a slice of plain structs and build the
  map in a loop, as `clean/pdf_schema.go` does.

The compiler can also run such a function in an interpreter instead of stopping.
Do not turn that on: it is far slower, and nothing would show it. `GeneratedMethodLimitTest`
fails if it happens.

## Build and test

```sh
cd java
mvn verify           # builds the module with Go, compiles it with Chicory, runs the tests
```

`mvn verify` also checks that the hot functions stay under HotSpot's compile limit, and
that every Go function fits one JVM method (see "Method size").
Two scripts are run by hand: `scripts/gate_cli.py` compares the in-process output
with the native command byte for byte, and `scripts/bench-commons.sh` benchmarks
against Apache Commons Imaging (a test-scope dependency only).

## Service (for `connect`)

`mediaclean-serve` (in `cmd/mediaclean-serve`, Go) answers `POST /v1/clean` and
`POST /v1/inspect` with the file as the body, and `GET /healthz`. Container:
`java/container/Dockerfile`. It has no authentication: keep it on a private network.

## Licence

MIT, as the repository. Third-party components are listed in [NOTICE](NOTICE).
