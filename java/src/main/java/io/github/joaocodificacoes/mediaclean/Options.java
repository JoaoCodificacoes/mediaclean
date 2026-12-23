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

    /** The largest input the client sends by default. Matches the service default. */
    public static final long DEFAULT_MAX_INPUT_BYTES = 256L << 20;

    /** Time allowed for one call when none is set. */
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

    /** Largest accepted input in bytes; 0 for the default. */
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

        /** See {@link Options#maxInputBytes()}. Must not be negative. */
        public Builder maxInputBytes(long v) { this.maxInputBytes = nonNegative(v, "maxInputBytes"); return this; }

        /** See {@link Options#maxDecompressedBytes()}. Must not be negative. */
        public Builder maxDecompressedBytes(long v) { this.maxDecompressedBytes = nonNegative(v, "maxDecompressedBytes"); return this; }

        /** See {@link Options#maxEntries()}. Must not be negative. */
        public Builder maxEntries(int v) { this.maxEntries = (int) nonNegative(v, "maxEntries"); return this; }

        /** See {@link Options#maxDepth()}. Must not be negative. */
        public Builder maxDepth(int v) { this.maxDepth = (int) nonNegative(v, "maxDepth"); return this; }

        /** See {@link Options#maxPixels()}. Must not be negative. */
        public Builder maxPixels(long v) { this.maxPixels = nonNegative(v, "maxPixels"); return this; }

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

        private static long nonNegative(long v, String name) {
            if (v < 0) {
                throw new IllegalArgumentException(name + " must not be negative");
            }
            return v;
        }
    }
}
