package io.github.joaocodificacoes.mediaclean;

import java.util.Objects;

/**
 * A cleaned file and its report.
 *
 * <p>{@link #data()} returns the array this object holds, not a copy, so a large
 * file is not copied twice. Do not modify it.
 */
public final class Result {

    private final byte[] data;
    private final Report report;

    /**
     * Creates a result.
     *
     * @param format the detected format name
     * @param data the cleaned bytes; the array is kept, not copied
     * @param report the report for the file
     */
    public Result(String format, byte[] data, Report report) {
        Objects.requireNonNull(format, "format");
        this.data = Objects.requireNonNull(data, "data");
        this.report = Objects.requireNonNull(report, "report");
    }

    /** The format name, the same as {@code report().format()}. */
    public String format() { return report.format(); }

    /** The cleaned bytes. Do not modify the array. */
    public byte[] data() { return data; }

    /** What was removed and kept. */
    public Report report() { return report; }

    /** Omits the bytes, to keep logs small. */
    @Override
    public String toString() {
        return "Result[format=" + report.format() + ", bytes=" + data.length + ", report=" + report + "]";
    }
}
