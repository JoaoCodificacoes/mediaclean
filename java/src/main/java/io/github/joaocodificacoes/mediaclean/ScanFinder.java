package io.github.joaocodificacoes.mediaclean;

import java.lang.invoke.MethodHandles;
import java.lang.invoke.VarHandle;
import java.nio.ByteOrder;

/**
 * Finds the next candidate of a JPEG entropy-coded scan: the first 0xFF that is
 * followed by a byte other than 0x00 and a restart marker (0xD0 to 0xD7). This is
 * the host side of the {@code mediaclean.scan_ff} import; the Go code in
 * clean/jpeg_host.go checks each answer, and clean/testdata/scan_ff_vectors.txt
 * holds the answers the Go reference gives.
 *
 * <p>The bytes are read in chunks, so the module's memory is not copied whole and
 * the answer is always about the bytes the module holds at the time of the call.
 * Each chunk carries one byte of lookahead, so a 0xFF at a chunk boundary is judged
 * against the byte that follows it.
 */
final class ScanFinder {

    /** Bytes read from the module per chunk. */
    static final int CHUNK = 64 * 1024;

    /** Reads eight bytes at once, little-endian: one load on HotSpot. */
    private static final VarHandle LONGS = MethodHandles.byteArrayViewVarHandle(long[].class, ByteOrder.LITTLE_ENDIAN);

    private ScanFinder() {
    }

    /** Returns {@code length} bytes starting at {@code offset} of the source. */
    interface Reader {
        byte[] read(int offset, int length);
    }

    /**
     * True if one of the eight bytes at j is 0xFF. The test is exact: a zero byte in
     * the complement of the word is found, and the caller then looks byte by byte.
     */
    private static boolean hasFF(byte[] b, int j) {
        long x = ~((long) LONGS.get(b, j));
        return ((x - 0x0101010101010101L) & ~x & 0x8080808080808080L) != 0;
    }

    /**
     * Returns the offset of the first candidate in [from, n), or {@code n} if
     * there is none. A 0xFF in the last byte has no following byte, so it is not
     * a candidate.
     */
    static int find(Reader src, int from, int n, int chunk) {
        int pos = from;
        while (pos < n) {
            int want = Math.min(chunk + 1, n - pos);
            byte[] b = src.read(pos, want);
            int limit = want == n - pos ? want : Math.min(chunk, want);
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
                    int next = b[j + 1] & 0xFF;
                    if (next != 0x00 && (next < 0xD0 || next > 0xD7)) {
                        return pos + j;
                    }
                }
                j++;
            }
            pos += limit;
        }
        return n;
    }
}
