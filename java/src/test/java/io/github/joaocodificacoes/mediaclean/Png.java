package io.github.joaocodificacoes.mediaclean;

import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
import java.util.zip.CRC32;
import java.util.zip.Deflater;

/** Builds small PNG files for tests, with a text chunk that carries a fake author. */
final class Png {

    private Png() {
    }

    /** A 4x4 grey PNG with a tEXt chunk "Author" set to {@code author}. */
    static byte[] withAuthor(String author) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        out.writeBytes(new byte[] {(byte) 0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'});
        chunk(out, "IHDR", new byte[] {0, 0, 0, 4, 0, 0, 0, 4, 8, 0, 0, 0, 0});
        chunk(out, "tEXt", ("Author\0" + author).getBytes(StandardCharsets.ISO_8859_1));
        byte[] raw = new byte[4 * (1 + 4)];
        for (int y = 0; y < 4; y++) {
            raw[y * 5] = 0;
            for (int x = 0; x < 4; x++) {
                raw[y * 5 + 1 + x] = (byte) (x * 60 + y * 10);
            }
        }
        Deflater d = new Deflater();
        d.setInput(raw);
        d.finish();
        byte[] buf = new byte[256];
        ByteArrayOutputStream z = new ByteArrayOutputStream();
        while (!d.finished()) {
            int n = d.deflate(buf);
            z.write(buf, 0, n);
        }
        chunk(out, "IDAT", z.toByteArray());
        chunk(out, "IEND", new byte[0]);
        return out.toByteArray();
    }

    private static void chunk(ByteArrayOutputStream out, String type, byte[] body) {
        byte[] t = type.getBytes(StandardCharsets.US_ASCII);
        int n = body.length;
        out.write((n >>> 24) & 0xFF);
        out.write((n >>> 16) & 0xFF);
        out.write((n >>> 8) & 0xFF);
        out.write(n & 0xFF);
        out.writeBytes(t);
        out.writeBytes(body);
        CRC32 crc = new CRC32();
        crc.update(t);
        crc.update(body);
        long c = crc.getValue();
        out.write((int) (c >>> 24) & 0xFF);
        out.write((int) (c >>> 16) & 0xFF);
        out.write((int) (c >>> 8) & 0xFF);
        out.write((int) c & 0xFF);
    }
}
