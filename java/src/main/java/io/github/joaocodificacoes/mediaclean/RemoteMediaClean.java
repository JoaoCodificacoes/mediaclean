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
 * {@link MediaClean} that sends each file to a MediaClean HTTP service (the
 * {@code mediaclean-serve} command). It is the option for cleaning in another
 * process; the default is the in-process cleaner. Calls are bounded by a
 * semaphore, and a call that cannot get a slot in time fails with
 * {@link ServiceUnavailableException}.
 */
final class RemoteMediaClean implements MediaClean {

    /** Media type of the answer that carries a cleaned file or a refusal. */
    static final String RECORD_TYPE = "application/x-mediaclean-record";

    private final URI endpoint;
    private final HttpClient http;
    private final Semaphore slots;
    private final Duration acquireTimeout;

    RemoteMediaClean(URI endpoint, int maxConcurrent, Duration acquireTimeout, Duration connectTimeout) {
        if (maxConcurrent < 1 || maxConcurrent > 64) {
            throw new IllegalArgumentException("maxConcurrent must be from 1 to 64");
        }
        this.endpoint = endpoint;
        this.http = HttpClient.newBuilder()
                .version(HttpClient.Version.HTTP_1_1)
                .connectTimeout(connectTimeout)
                .build();
        this.slots = new Semaphore(maxConcurrent, true);
        this.acquireTimeout = acquireTimeout;
    }

    @Override
    public void close() {
        // Nothing to release: the connection pool belongs to the HttpClient.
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
    @Override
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
    @Override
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
        Wire.Decoded d = Wire.decodeFull(response.body());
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
}
