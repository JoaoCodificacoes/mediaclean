package io.github.joaocodificacoes.mediaclean;

import java.lang.invoke.MethodHandles;
import java.lang.invoke.VarHandle;
import java.nio.ByteOrder;

/**
 * Finds the next candidate of a JPEG entropy-coded scan: a 0xFF followed by a byte
 * that is neither 0x00, 0xFF nor a restart marker (0xD0 to 0xD7). This is the host
 * side of the {@code mediaclean.scan_ff} import. The Go code in clean/jpeg_host.go
 * checks each answer, and clean/testdata/scan_ff_vectors.txt holds the answers the
 * Go reference gives; the Java test checks this class against the same file.
 *
 * <p>Bytes are read in chunks, so the module's memory is not copied whole. The first
 * chunk is {@link #MIN_CHUNK} bytes and each later chunk doubles, up to the maximum,
 * so a candidate near the start costs a small read. Each chunk carries one byte of
 * lookahead, so a 0xFF at a chunk boundary is judged against the byte after it.
 */
final class ScanFinder {

    /** Largest chunk read from the module. */
    static final int CHUNK = 64 * 1024;

    /** First chunk read; later chunks double up to the maximum. */
    static final int MIN_CHUNK = 256;

    /** Reads eight bytes at once, little-endian: one load on HotSpot. */
    private static final VarHandle LONGS = MethodHandles.byteArrayViewVarHandle(long[].class, ByteOrder.LITTLE_ENDIAN);

    private ScanFinder() {
    }

    /** Returns {@code length} bytes starting at {@code offset} of the source. */
    interface Reader {
        byte[] read(int offset, int length);
    }

    /**
     * Returns the offset of the first candidate in [from, n), or {@code n} if there is
     * none. A 0xFF in the last byte has no following byte, so it is not a candidate.
     */
    static int find(Reader src, int from, int n, int chunk) {
        int size = Math.min(MIN_CHUNK, chunk);
        int pos = from;
        while (pos < n) {
            int want = Math.min(size + 1, n - pos);
            byte[] b = src.read(pos, want);
            int limit = want == n - pos ? want : size;
            int j = 0;
            while (j < limit) {
                while (j + 8 <= limit && !hasFF(b, j)) {
                    j += 8;
                }
                if (j >= limit) {
                    break;
                }
                if (b[j] == (byte) 0xFF) {
                    if (pos + j + 1 >= n) {
                        return n;
                    }
                    if (isCandidate(b[j + 1] & 0xFF)) {
                        return pos + j;
                    }
                }
                j++;
            }
            pos += limit;
            size = Math.min(size * 2, chunk);
        }
        return n;
    }

    /** True for the byte after a 0xFF that ends a scan: not 0x00, 0xFF or a restart marker. */
    static boolean isCandidate(int next) {
        return next != 0x00 && next != 0xFF && (next < 0xD0 || next > 0xD7);
    }

    /**
     * True if one of the eight bytes at j is 0xFF. The test is exact: a zero byte in
     * the complement of the word is found, and the caller then looks byte by byte.
     */
    private static boolean hasFF(byte[] b, int j) {
        long x = ~((long) LONGS.get(b, j));
        return ((x - 0x0101010101010101L) & ~x & 0x8080808080808080L) != 0;
    }
}
