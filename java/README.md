# MediaClean for Java

Removes hidden data from files (GPS, device, author, dates, edit history, comments,
embedded thumbnails) from a JVM application. The cleaning runs in a MediaClean
service, which uses the same Go code as the `mediaclean` command. The Java package
sends the bytes, decodes the answer and turns refusals into typed exceptions.

The decision behind this design, and the measurements, are in
[docs/results/java.md](../docs/results/java.md). An in-process WebAssembly build was
measured and rejected for photos: it is about 40 times slower than the native code.

## Requirements

- Java 17 or later.
- A running `mediaclean-serve` (see Service below).

## Usage

The API mirrors the Go library: `clean` returns the cleaned bytes and a report,
`inspect` returns only the report.

```java
import io.github.joaocodificacoes.mediaclean.*;
import java.net.URI;
import java.time.Duration;

MediaClean cleaner = MediaClean.builder(URI.create("http://mediaclean.internal:8080"))
        .maxConcurrent(4)                       // calls in flight at once
        .acquireTimeout(Duration.ofSeconds(5))  // wait for a slot this long, then fail
        .build();

Options options = Options.builder()
        .removeHiddenContent(false)             // comments, tracked changes stay (reported as kept)
        .timeout(Duration.ofSeconds(20))
        .build();

try {
    Result result = cleaner.clean(uploadBytes, options);
    byte[] cleaned = result.data();
    for (Finding f : result.report().removed()) {
        log.info("removed {} x{} at {}", f.kind(), f.count(), f.location());
    }
} catch (UnsupportedFormatException e) {
    // the bytes are not a format the service handles
} catch (MalformedFileException | EncryptedFileException e) {
    // the file is broken or encrypted; reject the upload
} catch (LimitExceededException e) {
    // too large for the service limit
} catch (CleaningTimeoutException | ServiceUnavailableException e) {
    // retry later or fail the upload
}
```

Spring-style wiring, with the URL in configuration:

```java
@Configuration
class MediaCleanConfig {
    @Bean
    MediaClean mediaClean(@Value("${mediaclean.url}") URI url) {
        return MediaClean.builder(url).maxConcurrent(4).build();
    }
}

@Service
class UploadCleaner {
    private final MediaClean cleaner;

    UploadCleaner(MediaClean cleaner) {
        this.cleaner = cleaner;
    }

    byte[] strip(byte[] upload) {
        return cleaner.clean(upload, Options.defaults()).data();
    }
}
```

`MediaClean` is thread-safe. Its concurrency bound is the `maxConcurrent` setting.
Formats are not listed in Java: the service reports each format by name, and a
format added to the Go code needs no change here.

## Errors

All failures extend `MediaCleanException` (unchecked). A refusal of the file extends
`FileRefusedException`: `UnsupportedFormatException`, `MalformedFileException`,
`EncryptedFileException`, `LimitExceededException`. A slow service throws
`CleaningTimeoutException`. A busy, unreachable or unexpected answer throws
`ServiceUnavailableException`. Messages never contain file contents.

`Finding.toString()` omits the removed value, which is private data. `Options.includeValues`
puts the value into the report; use it only for a trusted caller.

## Limits and what the client does

- `Options.maxInputBytes` (default 256 MiB) is checked before any call is sent.
- Limits in `Options` are sent to the service. The service only lowers them, never
  raises them above its own settings.
- The client holds the input, the answer and one copy of the cleaned bytes in heap:
  about two to three times the file size. The service needs its own memory on top.

## Service

`mediaclean-serve` answers `POST /v1/clean` and `POST /v1/inspect` with the body
as the file, and `GET /healthz`. Flags: `-addr`, `-timeout`, `-max-concurrent`,
`-max-bytes`. The container image is defined in `java/container/Dockerfile`, built
from the repository root:

```sh
docker build -f java/container/Dockerfile -t mediaclean-serve .
docker run --rm -p 8080:8080 --memory 1200m mediaclean-serve
```

Keep the service on a private network. It has no authentication: it does not log
request bodies and does not write files.

## Build and test

```sh
cd java
mvn verify
```

The tests use a local fake service. The byte-identity gate against the native
command is `scripts/gate_cli.py` (see docs/results/java.md for the command).

## Licence

MIT, as the repository. See NOTICE for third-party components.
