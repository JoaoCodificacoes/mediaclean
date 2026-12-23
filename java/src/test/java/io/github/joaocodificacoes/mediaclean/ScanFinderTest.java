package io.github.joaocodificacoes.mediaclean;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Arrays;
import java.util.HexFormat;
import java.util.List;
import org.junit.jupiter.api.Test;

/**
 * Checks ScanFinder against the Go reference answers in
 * clean/testdata/scan_ff_vectors.txt (one line per input: hex data, start, answer),
 * and checks the bytes it reads from the module. Time is not measured: a read count
 * is exact and does not depend on the machine.
 */
class ScanFinderTest {

    private static final Path GOLDEN = Path.of("..", "clean", "testdata", "scan_ff_vectors.txt");

    /** A reader over a byte array that counts the bytes asked for. */
    static final class Counting implements ScanFinder.Reader {
        private final byte[] data;
        long bytesRead;

        Counting(byte[] data) {
            this.data = data;
        }

        @Override
        public byte[] read(int offset, int length) {
            bytesRead += length;
            return Arrays.copyOfRange(data, offset, offset + length);
        }
    }

    @Test
    void matchesTheGoReferenceForEveryChunkSize() throws Exception {
        List<String> lines = Files.readAllLines(GOLDEN, StandardCharsets.UTF_8);
        assertTrue(lines.size() > 1000, "golden file too small: " + lines.size());
        int checked = 0;
        for (String line : lines) {
            String[] f = line.split(" ", -1);
            byte[] data = HexFormat.of().parseHex(f[0]);
            int start = Integer.parseInt(f[1]);
            int want = Integer.parseInt(f[2]);
            for (int chunk : new int[] {1, 2, 3, 7, 64, 300, ScanFinder.CHUNK}) {
                int got = ScanFinder.find(new Counting(data), start, data.length, chunk);
                assertEquals(want, got, "data " + f[0] + " start " + start + " chunk " + chunk);
                checked++;
            }
        }
        assertEquals(lines.size() * 7, checked);
    }

    @Test
    void lookaheadAtAChunkBoundaryIsJudgedAgainstTheNextByte() {
        byte[] data = {0x01, (byte) 0xFF, (byte) 0xD9};
        assertEquals(1, ScanFinder.find(new Counting(data), 0, data.length, 2));
        // Both 0xFF bytes are stuffed or restart markers, so there is no candidate.
        byte[] stuffed = {0x01, (byte) 0xFF, 0x00, (byte) 0xFF, (byte) 0xD0};
        assertEquals(5, ScanFinder.find(new Counting(stuffed), 0, stuffed.length, 2));
    }

    /** Scans a run with the Go driver's rule: one search per scan, then past the marker. */
    private static long bytesReadToEnd(byte[] data) {
        Counting c = new Counting(data);
        int pos = 0;
        while (pos < data.length) {
            int k = ScanFinder.find(c, pos, data.length, ScanFinder.CHUNK);
            if (k >= data.length) {
                break;
            }
            pos = k + 2;
        }
        return c.bytesRead;
    }

    @Test
    void bytesReadAreLinearInTheInput() {
        int n = 200 * 1024;
        byte[] ffRun = new byte[n];
        Arrays.fill(ffRun, (byte) 0xFF);
        byte[] ffPairs = new byte[n];
        for (int i = 0; i < n; i += 2) {
            ffPairs[i] = (byte) 0xFF;
            ffPairs[i + 1] = 0x00;
        }
        byte[] restarts = new byte[n];
        for (int i = 0; i < n; i += 2) {
            restarts[i] = (byte) 0xFF;
            restarts[i + 1] = (byte) 0xD0;
        }
        // Thousands of tiny scans: two data bytes, then a 0xFF 0xDA marker, repeated.
        byte[] tiny = new byte[4 * 10_000];
        for (int i = 0; i < tiny.length; i += 4) {
            tiny[i] = 0x12;
            tiny[i + 1] = 0x34;
            tiny[i + 2] = (byte) 0xFF;
            tiny[i + 3] = (byte) 0xDA;
        }
        for (byte[] data : List.of(ffRun, ffPairs, restarts, tiny)) {
            long read = bytesReadToEnd(data);
            // Linear: the first chunk is 257 bytes, so the worst case here is a 4-byte scan
            // that costs 257 bytes read, about 64 bytes per input byte (2,561,872 for 40,000).
            // A search that read a full 64 KiB chunk per scan would fail this bound.
            assertTrue(read <= 65L * data.length + 4096,
                    "read " + read + " bytes for " + data.length + " input bytes");
        }
    }
}
