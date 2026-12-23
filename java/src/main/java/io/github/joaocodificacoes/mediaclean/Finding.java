package io.github.joaocodificacoes.mediaclean;

import java.util.Objects;

/**
 * One group of items of one kind in one place in the file.
 *
 * @param kind a stable identifier such as {@code gps}, {@code device} or {@code author}
 * @param location where in the file the items were, for example {@code Exif/GPS}
 * @param count how many items the group holds
 * @param value the removed text; empty unless {@link Options#includeValues()} was set
 */
public record Finding(String kind, String location, int count, String value) {

    /** Checks that the strings are not null. */
    public Finding {
        Objects.requireNonNull(kind, "kind");
        Objects.requireNonNull(location, "location");
        Objects.requireNonNull(value, "value");
    }

    /** Omits the value, which is private data, so a logged finding does not leak it. */
    @Override
    public String toString() {
        return "Finding[kind=" + kind + ", location=" + location + ", count=" + count + "]";
    }
}
