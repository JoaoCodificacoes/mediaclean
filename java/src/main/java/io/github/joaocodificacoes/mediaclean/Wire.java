package io.github.joaocodificacoes.mediaclean;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

/**
 * Decodes the binary record the service sends. The layout is documented in
 * {@code internal/wire/wire.go}: little-endian integers, and strings and byte
 * slices as a length followed by the bytes. Every length is checked against the
 * bytes that remain before anything is allocated.
 */
final class Wire {

    static final int OK = 0;
    static final int UNSUPPORTED = 1;
    static final int MALFORMED = 2;
    static final int ENCRYPTED = 3;
    static final int LIMIT = 4;
    static final int INTERNAL = 5;
    static final int TIMEOUT = 6;

    /** Smallest possible finding: three length fields and a count. */
    private static final int MIN_FINDING_BYTES = 16;

    private Wire() {
    }

    /** One decoded record. Fields that do not apply to the status are empty. */
    record Decoded(int status, String message, String format, byte[] data,
                   List<Finding> removed, List<Finding> kept) {
    }

    static Decoded decode(byte[] record) {
        if (record.length < 8) {
            throw new MediaCleanException("the service sent a truncated record");
        }
        ByteBuffer b = ByteBuffer.wrap(record).order(ByteOrder.LITTLE_ENDIAN);
        long total = u32(b);
        if (total != record.length) {
            throw new MediaCleanException("the service sent a record with a wrong length");
        }
        int status = (int) u32(b);
        if (status != OK) {
            return new Decoded(status, str(b), null, null, List.of(), List.of());
        }
        String format = str(b);
        byte[] data = bytes(b);
        List<Finding> removed = findings(b);
        List<Finding> kept = findings(b);
        if (b.hasRemaining()) {
            throw new MediaCleanException("the service sent extra bytes in a record");
        }
        return new Decoded(OK, "", format, data, removed, kept);
    }

    private static long u32(ByteBuffer b) {
        need(b, 4);
        return Integer.toUnsignedLong(b.getInt());
    }

    private static String str(ByteBuffer b) {
        return new String(bytes(b), StandardCharsets.UTF_8);
    }

    private static byte[] bytes(ByteBuffer b) {
        long n = u32(b);
        need(b, n);
        byte[] out = new byte[(int) n];
        b.get(out);
        return out;
    }

    private static List<Finding> findings(ByteBuffer b) {
        long n = u32(b);
        if (n > b.remaining() / MIN_FINDING_BYTES) {
            throw new MediaCleanException("the service sent more findings than the record holds");
        }
        List<Finding> out = new ArrayList<>((int) n);
        for (long i = 0; i < n; i++) {
            String kind = str(b);
            String location = str(b);
            long count = u32(b);
            String value = str(b);
            out.add(new Finding(kind, location, (int) Math.min(count, Integer.MAX_VALUE), value));
        }
        return List.copyOf(out);
    }

    private static void need(ByteBuffer b, long n) {
        if (n < 0 || n > b.remaining()) {
            throw new MediaCleanException("the service sent a record that does not match its layout");
        }
    }
}
