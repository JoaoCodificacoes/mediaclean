package io.github.joaocodificacoes.mediaclean;

import java.net.URI;
import java.time.Duration;
import java.util.Objects;

/**
 * Removes hidden data (GPS, device and author details, dates, edit history,
 * comments, embedded thumbnails) from files.
 *
 * <p>The default implementation runs in-process: the cleaner is a WebAssembly
 * module, compiled to JVM bytecode when the library is built, and it runs inside
 * your JVM with no native library, no external process and no network access.
 * Start with {@link #create()}:
 *
 * <pre>{@code
 * try (MediaClean cleaner = MediaClean.create()) {
 *     Result result = cleaner.clean(upload, Options.defaults());
 *     byte[] cleaned = result.data();
 * }
 * }</pre>
 *
 * <p>{@link #connect(URI)} returns a client for a MediaClean HTTP service instead.
 * It is a separate option for when the cleaning must run in another process. It
 * shares {@link Options}, {@link Report} and the exceptions with this one.
 *
 * <p>Implementations are thread-safe. Close an in-process instance when you have
 * finished with it; {@link #close()} releases its threads and memory.
 */
public interface MediaClean extends AutoCloseable {

    /**
     * Creates an in-process cleaner with the default pool and memory settings.
     *
     * @return a new cleaner; close it when done
     */
    static MediaClean create() {
        return builder().build();
    }

    /**
     * Starts a builder for an in-process cleaner.
     *
     * @return a builder with the defaults set
     */
    static Builder builder() {
        return new Builder();
    }

    /**
     * Returns a client for a MediaClean HTTP service. The file is sent to the
     * service, so this runs in another process.
     *
     * @param endpoint the service's base address, for example {@code http://127.0.0.1:8080}
     * @return a client; closing it is a no-op
     */
    static MediaClean connect(URI endpoint) {
        Objects.requireNonNull(endpoint, "endpoint");
        return new RemoteMediaClean(endpoint, 4, Duration.ofSeconds(5), Duration.ofSeconds(5));
    }

    /**
     * Cleans a file.
     *
     * @param data the file bytes; not modified
     * @param options cleaning options, or {@code null} for {@link Options#defaults()}
     * @return the cleaned bytes and the report of what was removed and kept
     * @throws UnsupportedFormatException the bytes are not a format the cleaner handles
     * @throws MalformedFileException the file claims a format but its structure is broken
     * @throws EncryptedFileException the content is encrypted and cannot be checked
     * @throws LimitExceededException the file is larger than a limit, or the memory budget
     * @throws CleaningTimeoutException the time budget ran out; the work was stopped
     * @throws CleanerBusyException every cleaner in the pool stayed busy for the whole wait
     * @throws MediaCleanException any other failure; the message never contains file contents
     */
    Result clean(byte[] data, Options options);

    /**
     * Reports what {@link #clean(byte[], Options)} would remove and keep, without
     * returning the cleaned bytes. Refusals are the same as for {@code clean}.
     *
     * @param data the file bytes; not modified
     * @param options cleaning options, or {@code null} for {@link Options#defaults()}
     * @return the report
     */
    Report inspect(byte[] data, Options options);

    /** Releases the cleaner's threads and memory. Calls after this fail with {@link IllegalStateException}. */
    @Override
    void close();

    /** Builder for the in-process cleaner. */
    final class Builder {

        private int poolSize = 2;
        private long maxInstanceMemoryBytes = InProcessMediaClean.DEFAULT_MAX_INSTANCE_MEMORY;
        private Duration acquireTimeout = Duration.ofSeconds(5);

        private Builder() {
        }

        /**
         * Cleaners that can run at once. Each one holds up to
         * {@link #maxInstanceMemory(long)} of memory, so the most the pool can hold
         * is this number times that size. Default 2.
         *
         * @param poolSize a number from 1 to 16
         * @return this builder
         */
        public Builder poolSize(int poolSize) {
            if (poolSize < 1 || poolSize > 16) {
                throw new IllegalArgumentException("poolSize must be from 1 to 16");
            }
            this.poolSize = poolSize;
            return this;
        }

        /**
         * Largest memory one cleaner may use, in bytes. A file that needs more is
         * refused with {@link LimitExceededException}. Default 256 MiB; at least 8 MiB.
         *
         * @param bytes the memory cap per cleaner
         * @return this builder
         */
        public Builder maxInstanceMemory(long bytes) {
            if (bytes < InProcessMediaClean.MIN_INSTANCE_MEMORY || bytes > InProcessMediaClean.MAX_INSTANCE_MEMORY) {
                throw new IllegalArgumentException("maxInstanceMemory must be from 8 MiB to 2 GiB");
            }
            this.maxInstanceMemoryBytes = bytes;
            return this;
        }

        /**
         * How long a call waits for a free cleaner before it fails. Default 5 seconds.
         *
         * @param acquireTimeout a positive duration
         * @return this builder
         */
        public Builder acquireTimeout(Duration acquireTimeout) {
            if (acquireTimeout == null || acquireTimeout.isNegative() || acquireTimeout.isZero()) {
                throw new IllegalArgumentException("acquireTimeout must be positive");
            }
            this.acquireTimeout = acquireTimeout;
            return this;
        }

        /**
         * Builds the cleaner. This loads the module, which takes a few hundred
         * milliseconds the first time in a JVM.
         *
         * @return a new in-process cleaner
         */
        public MediaClean build() {
            return new InProcessMediaClean(poolSize, maxInstanceMemoryBytes, acquireTimeout);
        }
    }
}
