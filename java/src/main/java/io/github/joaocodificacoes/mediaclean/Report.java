package io.github.joaocodificacoes.mediaclean;

import java.util.List;
import java.util.Objects;

/**
 * What cleaning removed and what it kept on purpose. Immutable.
 *
 * <p>Nothing is left out silently: a structure is either in {@link #removed()} or
 * in {@link #kept()}.
 */
public final class Report {

    private final String format;
    private final List<Finding> removed;
    private final List<Finding> kept;

    /**
     * Creates a report. The lists are copied.
     *
     * @param format the format the service detected, as a stable name
     * @param removed findings for data that was removed
     * @param kept findings for data kept on purpose
     */
    public Report(String format, List<Finding> removed, List<Finding> kept) {
        this.format = Objects.requireNonNull(format, "format");
        this.removed = List.copyOf(removed);
        this.kept = List.copyOf(kept);
    }

    /** The detected format name, for example {@code JPEG}. It is passed through as the service reports it. */
    public String format() { return format; }

    /** Data that was removed. */
    public List<Finding> removed() { return removed; }

    /** Data kept on purpose. */
    public List<Finding> kept() { return kept; }

    @Override
    public boolean equals(Object o) {
        if (this == o) {
            return true;
        }
        return o instanceof Report r
                && format.equals(r.format)
                && removed.equals(r.removed)
                && kept.equals(r.kept);
    }

    @Override
    public int hashCode() {
        return Objects.hash(format, removed, kept);
    }

    @Override
    public String toString() {
        return "Report[format=" + format + ", removed=" + removed + ", kept=" + kept + "]";
    }
}
