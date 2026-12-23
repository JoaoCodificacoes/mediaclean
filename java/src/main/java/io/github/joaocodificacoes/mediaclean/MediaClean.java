package io.github.joaocodificacoes.mediaclean;

import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.net.http.HttpTimeoutException;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Objects;
import java.util.concurrent.Semaphore;

/**
 * Removes hidden data from files by calling a MediaClean HTTP service.
 *
 * <p>The cleaning itself runs in the service, which uses the same Go code as the
 * {@code mediaclean} command. This class sends the bytes, decodes the answer and
 * turns a refusal into a typed exception. Input and output stay in memory; the
 * client never touches the filesystem.
 *
 * <p>Instances are thread-safe. The number of calls in flight is bounded by
 * {@link Builder#maxConcurrent(int)}: a call that cannot get a slot within
 * {@link Builder#acquireTimeout(Duration)} fails with
 * {@link ServiceUnavailableException} instead of queueing without limit.
 *
 * <pre>{@code
 * MediaClean cleaner = MediaClean.builder(URI.create("http://127.0.0.1:8080")).build();
 * Result result = cleaner.clean(upload, Options.defaults());
 * }</pre>
 */
public final class MediaClean {

    /** Media type of the answer that carries a cleaned file or a refusal. */
    static final String RECORD_TYPE = "application/x-mediaclean-record";

    private final URI endpoint;
    private final HttpClient http;
    private final Semaphore slots;
    private final Duration acquireTimeout;

    private MediaClean(Builder b) {
        this.endpoint = b.endpoint;
        this.http = HttpClient.newBuilder()
                .version(HttpClient.Version.HTTP_1_1)
                .connectTimeout(b.connectTimeout)
                .build();
        this.slots = new Semaphore(b.maxConcurrent, true);
        this.acquireTimeout = b.acquireTimeout;
    }

    /** Starts a builder for a client that talks to the service at {@code endpoint}. */
    public static Builder builder(URI endpoint) {
        return new Builder(Objects.requireNonNull(endpoint, "endpoint"));
    }

    /**
     * Cleans a file with the given options.
     *
     * @param data the file bytes; not modified
     * @param options cleaning options, or {@code null} for {@link Options#defaults()}
     * @return the cleaned bytes and the report of what was removed and kept
     * @throws UnsupportedFormatException the bytes are not a format the service handles
     * @throws MalformedFileException the file claims a format but is broken
     * @throws EncryptedFileException the content is encrypted and cannot be checked
     * @throws LimitExceededException the file is larger than a limit
     * @throws CleaningTimeoutException the service did not finish in time
     * @throws ServiceUnavailableException the service is busy, unreachable or failed
     */
    public Result clean(byte[] data, Options options) {
        Wire.Decoded d = call("/v1/clean", data, options);
        return new Result(d.format(), d.data(), new Report(d.format(), d.removed(), d.kept()));
    }

    /**
     * Reports what {@link #clean(byte[], Options)} would remove and keep, without
     * returning the cleaned bytes. Refusals are the same as for {@code clean}.
     *
     * @param data the file bytes; not modified
     * @param options cleaning options, or {@code null} for {@link Options#defaults()}
     * @return the report
     */
    public Report inspect(byte[] data, Options options) {
        Wire.Decoded d = call("/v1/inspect", data, options);
        return new Report(d.format(), d.removed(), d.kept());
    }

    private Wire.Decoded call(String path, byte[] data, Options options) {
        Objects.requireNonNull(data, "data");
        Options o = options == null ? Options.defaults() : options;
        long limit = o.maxInputBytes() > 0 ? o.maxInputBytes() : Options.DEFAULT_MAX_INPUT_BYTES;
        if (data.length > limit) {
            throw new LimitExceededException("input is " + data.length + " bytes, limit is " + limit);
        }
        acquire();
        try {
            HttpRequest request = HttpRequest.newBuilder(uri(path, o))
                    .timeout(o.timeout() != null ? o.timeout() : Options.DEFAULT_TIMEOUT)
                    .header("Content-Type", "application/octet-stream")
                    .POST(HttpRequest.BodyPublishers.ofByteArray(data))
                    .build();
            HttpResponse<byte[]> response = http.send(request, HttpResponse.BodyHandlers.ofByteArray());
            return answer(response);
        } catch (HttpTimeoutException e) {
            throw new CleaningTimeoutException("the service did not answer in time", e);
        } catch (IOException e) {
            throw new ServiceUnavailableException("the service could not be reached", e);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new ServiceUnavailableException("the call was interrupted", e);
        } finally {
            slots.release();
        }
    }

    private void acquire() {
        try {
            if (!slots.tryAcquire(acquireTimeout.toMillis(), java.util.concurrent.TimeUnit.MILLISECONDS)) {
                throw new ServiceUnavailableException("too many calls in progress; try again");
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new ServiceUnavailableException("the call was interrupted", e);
        }
    }

    private static Wire.Decoded answer(HttpResponse<byte[]> response) {
        String type = response.headers().firstValue("Content-Type").orElse("");
        if (!type.startsWith(RECORD_TYPE)) {
            throw new ServiceUnavailableException("unexpected answer from the service (HTTP " + response.statusCode() + ")");
        }
        Wire.Decoded d = Wire.decode(response.body());
        switch (d.status()) {
            case Wire.OK:
                return d;
            case Wire.UNSUPPORTED:
                throw new UnsupportedFormatException(d.message());
            case Wire.MALFORMED:
                throw new MalformedFileException(d.message());
            case Wire.ENCRYPTED:
                throw new EncryptedFileException(d.message());
            case Wire.LIMIT:
                throw new LimitExceededException(d.message());
            case Wire.TIMEOUT:
                throw new CleaningTimeoutException(d.message());
            default:
                throw new MediaCleanException("the service failed: " + d.message());
        }
    }

    private URI uri(String path, Options o) {
        List<String> q = new ArrayList<>();
        flag(q, "hidden", o.removeHiddenContent());
        flag(q, "values", o.includeValues());
        flag(q, "drop_profile", o.dropColorProfile());
        if (o.timeout() != null) {
            q.add("timeout_ms=" + o.timeout().toMillis());
        }
        num(q, "max_input", o.maxInputBytes());
        num(q, "max_decompressed", o.maxDecompressedBytes());
        num(q, "max_entries", o.maxEntries());
        num(q, "max_depth", o.maxDepth());
        num(q, "max_pixels", o.maxPixels());
        String query = q.isEmpty() ? "" : "?" + String.join("&", q);
        return endpoint.resolve(path + query);
    }

    private static void flag(List<String> q, String name, boolean on) {
        if (on) {
            q.add(name + "=1");
        }
    }

    private static void num(List<String> q, String name, long v) {
        if (v > 0) {
            q.add(name + "=" + v);
        }
    }

    /** Builder for {@link MediaClean}. */
    public static final class Builder {
        private final URI endpoint;
        private int maxConcurrent = 4;
        private Duration acquireTimeout = Duration.ofSeconds(5);
        private Duration connectTimeout = Duration.ofSeconds(5);

        private Builder(URI endpoint) {
            this.endpoint = endpoint;
        }

        /** Calls allowed in flight at once. Default 4. Must be at least 1. */
        public Builder maxConcurrent(int maxConcurrent) {
            if (maxConcurrent < 1) {
                throw new IllegalArgumentException("maxConcurrent must be at least 1");
            }
            this.maxConcurrent = maxConcurrent;
            return this;
        }

        /** How long a call waits for a free slot before it fails. Default 5 seconds. */
        public Builder acquireTimeout(Duration acquireTimeout) {
            this.acquireTimeout = Objects.requireNonNull(acquireTimeout, "acquireTimeout");
            return this;
        }

        /** Connection timeout. Default 5 seconds. */
        public Builder connectTimeout(Duration connectTimeout) {
            this.connectTimeout = Objects.requireNonNull(connectTimeout, "connectTimeout");
            return this;
        }

        /** Builds the client. */
        public MediaClean build() {
            return new MediaClean(this);
        }
    }
}
