package io.github.joaocodificacoes.mediaclean;

import java.io.ByteArrayOutputStream;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;

/** Test-side encoder of the wire record, written from internal/wire/wire.go. */
final class Records {

    private final ByteArrayOutputStream body = new ByteArrayOutputStream();

    private Records() {
    }

    static Records start() {
        return new Records();
    }

    Records u32(long v) {
        ByteBuffer b = ByteBuffer.allocate(4).order(ByteOrder.LITTLE_ENDIAN);
        b.putInt((int) v);
        body.writeBytes(b.array());
        return this;
    }

    Records str(String s) {
        return bytes(s.getBytes(StandardCharsets.UTF_8));
    }

    Records bytes(byte[] p) {
        u32(p.length);
        body.writeBytes(p);
        return this;
    }

    Records finding(String kind, String location, int count, String value) {
        return str(kind).str(location).u32(count).str(value);
    }

    byte[] build() {
        byte[] b = body.toByteArray();
        ByteBuffer out = ByteBuffer.allocate(b.length + 4).order(ByteOrder.LITTLE_ENDIAN);
        out.putInt(b.length + 4).put(b);
        return out.array();
    }

    /** A successful record with one removed and one kept finding. */
    static byte[] okRecord(String format, byte[] data) {
        return start().u32(0).str(format).bytes(data)
                .u32(1).finding("gps", "Exif/GPS", 3, "")
                .u32(1).finding("color_profile", "ICC", 1, "")
                .build();
    }

    /** A refusal record with the given status and message. */
    static byte[] errorRecord(int status, String message) {
        return start().u32(status).str(message).build();
    }
}
