package io.github.joaocodificacoes.mediaclean;

import java.time.Duration;

/**
 * Options for one cleaning call. Immutable; build one with {@link #builder()}
 * or use {@link #defaults()}.
 *
 * <p>A limit of zero means the service default. The service never raises a limit
 * above its own value, so a client can only tighten them.
 */
public final class Options {

    /** The largest input accepted by default: 25 MiB. */
    public static final long DEFAULT_MAX_INPUT_BYTES = 25L << 20;

    /** The largest value {@link Builder#maxInputBytes(long)} accepts: 256 MiB. */
    public static final long MAX_INPUT_BYTES_LIMIT = 256L << 20;

    /** Largest decompressed size accepted: 256 MiB. */
    public static final long MAX_DECOMPRESSED_LIMIT = 256L << 20;

    /** Largest entry count accepted. */
    public static final int MAX_ENTRIES_LIMIT = 1_000_000;

    /** Deepest nesting accepted. */
    public static final int MAX_DEPTH_LIMIT = 64;

    /** Largest pixel count accepted: 400 million. */
    public static final long MAX_PIXELS_LIMIT = 400_000_000L;

    /** Time allowed for one call when none is set: 30 seconds. */
    public static final Duration DEFAULT_TIMEOUT = Duration.ofSeconds(30);

    private static final Options DEFAULTS = new Builder().build();

    private final boolean removeHiddenContent;
    private final boolean includeValues;
    private final boolean dropColorProfile;
    private final long maxInputBytes;
    private final long maxDecompressedBytes;
    private final int maxEntries;
    private final int maxDepth;
    private final long maxPixels;
    private final Duration timeout;

    private Options(Builder b) {
        this.removeHiddenContent = b.removeHiddenContent;
        this.includeValues = b.includeValues;
        this.dropColorProfile = b.dropColorProfile;
        this.maxInputBytes = b.maxInputBytes;
        this.maxDecompressedBytes = b.maxDecompressedBytes;
        this.maxEntries = b.maxEntries;
        this.maxDepth = b.maxDepth;
        this.maxPixels = b.maxPixels;
        this.timeout = b.timeout;
    }

    /** The default options: colour profiles kept, hidden content kept and reported, no values in the report. */
    public static Options defaults() {
        return DEFAULTS;
    }

    /** Starts a builder with every field at its default. */
    public static Builder builder() {
        return new Builder();
    }

    /** Remove comments, notes, tracked changes and hidden sheets or slides. Default false. */
    public boolean removeHiddenContent() { return removeHiddenContent; }

    /** Include removed text values in the report. They are private data. Default false. */
    public boolean includeValues() { return includeValues; }

    /** Remove embedded colour profiles. Default false. */
    public boolean dropColorProfile() { return dropColorProfile; }

    /** Largest accepted input in bytes; 0 for the default of 25 MiB. */
    public long maxInputBytes() { return maxInputBytes; }

    /** Largest decompressed size in bytes; 0 for the default. */
    public long maxDecompressedBytes() { return maxDecompressedBytes; }

    /** Largest number of boxes, chunks or entries walked; 0 for the default. */
    public int maxEntries() { return maxEntries; }

    /** Deepest nesting allowed; 0 for the default. */
    public int maxDepth() { return maxDepth; }

    /** Largest pixel count of an image; 0 for the default. */
    public long maxPixels() { return maxPixels; }

    /** Time allowed for the call, or {@code null} for {@link #DEFAULT_TIMEOUT}. */
    public Duration timeout() { return timeout; }

    /** Builder for {@link Options}. */
    public static final class Builder {
        private boolean removeHiddenContent;
        private boolean includeValues;
        private boolean dropColorProfile;
        private long maxInputBytes;
        private long maxDecompressedBytes;
        private int maxEntries;
        private int maxDepth;
        private long maxPixels;
        private Duration timeout;

        private Builder() {
        }

        /** See {@link Options#removeHiddenContent()}. */
        public Builder removeHiddenContent(boolean v) { this.removeHiddenContent = v; return this; }

        /** See {@link Options#includeValues()}. */
        public Builder includeValues(boolean v) { this.includeValues = v; return this; }

        /** See {@link Options#dropColorProfile()}. */
        public Builder dropColorProfile(boolean v) { this.dropColorProfile = v; return this; }

        /** See {@link Options#maxInputBytes()}. From 0 to {@link Options#MAX_INPUT_BYTES_LIMIT}. */
        public Builder maxInputBytes(long v) { this.maxInputBytes = range(v, 0, MAX_INPUT_BYTES_LIMIT, "maxInputBytes"); return this; }

        /** See {@link Options#maxDecompressedBytes()}. From 0 to {@link Options#MAX_DECOMPRESSED_LIMIT}. */
        public Builder maxDecompressedBytes(long v) { this.maxDecompressedBytes = range(v, 0, MAX_DECOMPRESSED_LIMIT, "maxDecompressedBytes"); return this; }

        /** See {@link Options#maxEntries()}. From 0 to {@link Options#MAX_ENTRIES_LIMIT}. */
        public Builder maxEntries(int v) { this.maxEntries = (int) range(v, 0, MAX_ENTRIES_LIMIT, "maxEntries"); return this; }

        /** See {@link Options#maxDepth()}. From 0 to {@link Options#MAX_DEPTH_LIMIT}. */
        public Builder maxDepth(int v) { this.maxDepth = (int) range(v, 0, MAX_DEPTH_LIMIT, "maxDepth"); return this; }

        /** See {@link Options#maxPixels()}. From 0 to {@link Options#MAX_PIXELS_LIMIT}. */
        public Builder maxPixels(long v) { this.maxPixels = range(v, 0, MAX_PIXELS_LIMIT, "maxPixels"); return this; }

        /** See {@link Options#timeout()}. Must be positive; {@code null} restores the default. */
        public Builder timeout(Duration v) {
            if (v != null && (v.isNegative() || v.isZero())) {
                throw new IllegalArgumentException("timeout must be positive");
            }
            this.timeout = v;
            return this;
        }

        /** Builds the options. */
        public Options build() {
            return new Options(this);
        }

        private static long range(long v, long min, long max, String name) {
            if (v < min || v > max) {
                throw new IllegalArgumentException(name + " must be from " + min + " to " + max);
            }
            return v;
        }
    }
}
