package io.github.joaocodificacoes.mediaclean;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.Arrays;
import java.util.Random;
import java.util.zip.GZIPOutputStream;
import org.junit.jupiter.api.Test;

class InProcessMediaCleanTest {

    private static String text(byte[] b) {
        return new String(b, StandardCharsets.ISO_8859_1);
    }

    @Test
    void cleansTheAuthorChunkAndKeepsTheImage() {
        try (MediaClean c = MediaClean.create()) {
            Result r = c.clean(Png.withAuthor("Ada Example"), Options.defaults());
            assertEquals("PNG", r.format());
            assertFalse(text(r.data()).contains("Ada Example"));
            assertTrue(r.report().removed().stream().anyMatch(f -> f.kind().equals("author")),
                    r.report().toString());
        }
    }

    @Test
    void inspectReportsWithoutReturningBytes() {
        try (MediaClean c = MediaClean.create()) {
            Report rep = c.inspect(Png.withAuthor("Ada Example"), null);
            assertEquals("PNG", rep.format());
            assertFalse(rep.removed().isEmpty());
        }
    }

    @Test
    void sameInputGivesSameBytesEveryCall() {
        byte[] in = Png.withAuthor("Ada Example");
        try (MediaClean c = MediaClean.create()) {
            byte[] first = c.clean(in, null).data();
            for (int i = 0; i < 20; i++) {
                assertArrayEquals(first, c.clean(in, null).data());
            }
        }
    }

    @Test
    void randomBytesAreRefusedAsUnsupported() {
        byte[] junk = new byte[4096];
        new Random(7).nextBytes(junk);
        try (MediaClean c = MediaClean.create()) {
            assertThrows(UnsupportedFormatException.class, () -> c.clean(junk, null));
            // The next call still works.
            assertEquals("PNG", c.clean(Png.withAuthor("x"), null).format());
        }
    }

    @Test
    void truncatedJpegIsRefusedAsMalformed() {
        byte[] bad = {(byte) 0xFF, (byte) 0xD8, (byte) 0xFF, (byte) 0xE1, 0x7F, (byte) 0xFF, 1, 2};
        try (MediaClean c = MediaClean.create()) {
            assertThrows(MalformedFileException.class, () -> c.clean(bad, null));
        }
    }

    @Test
    void inputOverTheLimitIsRefusedBeforeTheModuleRuns() {
        Options o = Options.builder().maxInputBytes(16).build();
        try (MediaClean c = MediaClean.create()) {
            assertThrows(LimitExceededException.class, () -> c.clean(Png.withAuthor("x"), o));
        }
    }

    @Test
    void inputThatCannotFitTheMemoryCapIsRefusedWithoutAllocating() {
        byte[] big = new byte[3 << 20];
        new Random(3).nextBytes(big);
        try (MediaClean c = MediaClean.builder().maxInstanceMemory(8L << 20).build()) {
            assertThrows(LimitExceededException.class, () -> c.clean(big, null));
            assertEquals("PNG", c.clean(Png.withAuthor("x"), null).format());
        }
    }

    @Test
    void oneAllocationOverTheMemoryCapIsALimit() throws IOException {
        // 40 MB of spaces: the module asks for one block that does not fit, long before
        // its memory is near the cap.
        ByteArrayOutputStream svgz = new ByteArrayOutputStream();
        try (GZIPOutputStream z = new GZIPOutputStream(svgz)) {
            z.write("<svg xmlns=\"http://www.w3.org/2000/svg\">".getBytes(StandardCharsets.UTF_8));
            byte[] spaces = new byte[1 << 20];
            Arrays.fill(spaces, (byte) ' ');
            for (int i = 0; i < 40; i++) {
                z.write(spaces);
            }
            z.write("</svg>".getBytes(StandardCharsets.UTF_8));
        }
        try (MediaClean c = MediaClean.builder().maxInstanceMemory(64L << 20).build()) {
            assertThrows(LimitExceededException.class, () -> c.clean(svgz.toByteArray(), null));
            assertEquals("PNG", c.clean(Png.withAuthor("x"), null).format());
        }
    }

    @Test
    void timeoutStopsTheWorkAndTheNextCallWorks() {
        byte[] in = Png.withAuthor("Ada Example");
        Options tiny = Options.builder().timeout(Duration.ofMillis(1)).build();
        try (MediaClean c = MediaClean.create()) {
            // The first call also builds the instance, which takes longer than 1 ms.
            assertThrows(CleaningTimeoutException.class, () -> c.clean(in, tiny));
            assertEquals("PNG", c.clean(in, null).format());
        }
    }

    @Test
    void interruptIsRestoredAndTheNextCallWorks() {
        byte[] in = Png.withAuthor("Ada Example");
        try (MediaClean c = MediaClean.create()) {
            Thread.currentThread().interrupt();
            try {
                assertThrows(MediaCleanException.class, () -> c.clean(in, null));
                assertTrue(Thread.currentThread().isInterrupted());
            } finally {
                Thread.interrupted();
            }
            assertEquals("PNG", c.clean(in, null).format());
        }
    }

    @Test
    void closeIsIdempotentAndLaterCallsFail() {
        MediaClean c = MediaClean.create();
        c.clean(Png.withAuthor("x"), null);
        c.close();
        c.close();
        assertThrows(IllegalStateException.class, () -> c.clean(Png.withAuthor("x"), null));
    }

    @Test
    void manyCreateUseCloseCyclesLeaveNoWatchdogThreads() throws InterruptedException {
        byte[] in = Png.withAuthor("Ada Example");
        for (int i = 0; i < 40; i++) {
            try (MediaClean c = MediaClean.builder().poolSize(1).build()) {
                assertEquals("PNG", c.clean(in, null).format());
            }
        }
        Thread.sleep(200);
        long watchdogs = Thread.getAllStackTraces().keySet().stream()
                .filter(t -> t.getName().equals("mediaclean-watchdog") && t.isAlive())
                .count();
        assertEquals(0, watchdogs);
    }

    @Test
    void builderRejectsOutOfRangeSettings() {
        assertThrows(IllegalArgumentException.class, () -> MediaClean.builder().poolSize(0));
        assertThrows(IllegalArgumentException.class, () -> MediaClean.builder().poolSize(17));
        assertThrows(IllegalArgumentException.class, () -> MediaClean.builder().maxInstanceMemory(1));
        assertThrows(IllegalArgumentException.class, () -> Options.builder().maxEntries(-1));
        assertThrows(IllegalArgumentException.class, () -> Options.builder().maxInputBytes(Options.MAX_INPUT_BYTES_LIMIT + 1));
    }
}
