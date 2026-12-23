package io.github.joaocodificacoes.mediaclean;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

/**
 * Decodes the binary records the cleaner returns. The layout is documented in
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

    /**
     * One decoded record. {@code data} is set for a full record; a meta record
     * carries only {@code dataLength}, and the bytes are read separately.
     */
    record Decoded(int status, String message, String format, byte[] data, long dataLength,
                   List<Finding> removed, List<Finding> kept) {
    }

    /** Decodes a full record, as the HTTP service sends it. */
    static Decoded decodeFull(byte[] record) {
        ByteBuffer b = start(record);
        int status = (int) u32(b);
        if (status != OK) {
            return error(status, b);
        }
        String format = str(b);
        byte[] data = bytes(b);
        List<Finding> removed = findings(b);
        List<Finding> kept = findings(b);
        end(b);
        return new Decoded(OK, "", format, data, data.length, removed, kept);
    }

    /**
     * Decodes a meta record, as the in-process cleaner returns it. Its data is
     * read from memory by the caller.
     */
    static Decoded decodeMeta(byte[] record) {
        ByteBuffer b = start(record);
        int status = (int) u32(b);
        if (status != OK) {
            return error(status, b);
        }
        String format = str(b);
        long dataLength = u32(b);
        List<Finding> removed = findings(b);
        List<Finding> kept = findings(b);
        end(b);
        return new Decoded(OK, "", format, null, dataLength, removed, kept);
    }

    private static Decoded error(int status, ByteBuffer b) {
        String message = str(b);
        end(b);
        return new Decoded(status, message, null, null, 0, List.of(), List.of());
    }

    private static ByteBuffer start(byte[] record) {
        if (record.length < 8) {
            throw new MediaCleanException("the cleaner returned a truncated record");
        }
        ByteBuffer b = ByteBuffer.wrap(record).order(ByteOrder.LITTLE_ENDIAN);
        long total = u32(b);
        if (total != record.length) {
            throw new MediaCleanException("the cleaner returned a record with a wrong length");
        }
        return b;
    }

    private static void end(ByteBuffer b) {
        if (b.hasRemaining()) {
            throw new MediaCleanException("the cleaner returned extra bytes in a record");
        }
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
            throw new MediaCleanException("the cleaner returned more findings than the record holds");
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
            throw new MediaCleanException("the cleaner returned a record that does not match its layout");
        }
    }
}
