package io.github.joaocodificacoes.mediaclean;

import static org.junit.jupiter.api.Assertions.assertEquals;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Arrays;
import java.util.HexFormat;
import java.util.List;
import org.junit.jupiter.api.Test;

/**
 * Checks ScanFinder against the Go reference answers in
 * clean/testdata/scan_ff_vectors.txt (one line per input: hex data, start, answer).
 * The chunk sizes include 1 and 2, so every boundary case of the lookahead is hit.
 */
class ScanFinderTest {

    private static final Path GOLDEN = Path.of("..", "clean", "testdata", "scan_ff_vectors.txt");

    @Test
    void matchesTheGoReferenceForEveryChunkSize() throws Exception {
        List<String> lines = Files.readAllLines(GOLDEN, StandardCharsets.UTF_8);
        assertEquals(true, lines.size() > 1000, "golden file too small: " + lines.size());
        int checked = 0;
        for (String line : lines) {
            String[] f = line.split(" ", -1);
            byte[] data = HexFormat.of().parseHex(f[0]);
            int start = Integer.parseInt(f[1]);
            int want = Integer.parseInt(f[2]);
            for (int chunk : new int[] {1, 2, 3, 7, 64, ScanFinder.CHUNK}) {
                int got = ScanFinder.find((off, len) -> Arrays.copyOfRange(data, off, off + len), start, data.length, chunk);
                assertEquals(want, got, "data " + f[0] + " start " + start + " chunk " + chunk);
                checked++;
            }
        }
        assertEquals(lines.size() * 6, checked);
    }

    @Test
    void lookaheadAtAChunkBoundaryIsJudgedAgainstTheNextByte() {
        // 0xFF is the last byte of the first chunk; the byte after it is 0xD9.
        byte[] data = {0x01, (byte) 0xFF, (byte) 0xD9};
        assertEquals(1, ScanFinder.find((off, len) -> Arrays.copyOfRange(data, off, off + len), 0, data.length, 2));
        // Both 0xFF bytes are stuffed or restart markers, so there is no candidate: the answer is the length.
        byte[] stuffed = {0x01, (byte) 0xFF, 0x00, (byte) 0xFF, (byte) 0xD0};
        assertEquals(5, ScanFinder.find((off, len) -> Arrays.copyOfRange(stuffed, off, off + len), 0, stuffed.length, 2));
    }
}
