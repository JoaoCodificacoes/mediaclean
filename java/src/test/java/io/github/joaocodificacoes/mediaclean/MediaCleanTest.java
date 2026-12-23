package io.github.joaocodificacoes.mediaclean;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

class MediaCleanTest {

    /** What the fake service does for each request. */
    interface Handler {
        void handle(String query, byte[] body, com.sun.net.httpserver.HttpExchange ex) throws IOException;
    }

    private HttpServer server;
    private URI endpoint;
    private final AtomicInteger requests = new AtomicInteger();
    private final AtomicReference<String> lastQuery = new AtomicReference<>();
    private volatile Handler handler;

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.setExecutor(java.util.concurrent.Executors.newCachedThreadPool());
        server.createContext("/", ex -> {
            requests.incrementAndGet();
            byte[] body = ex.getRequestBody().readAllBytes();
            String q = ex.getRequestURI().getRawQuery();
            lastQuery.set(q == null ? "" : q);
            handler.handle(q, body, ex);
        });
        server.start();
        endpoint = URI.create("http://127.0.0.1:" + server.getAddress().getPort());
        handler = (q, body, ex) -> send(ex, 200, Records.okRecord("JPEG", body));
    }

    @AfterEach
    void stop() {
        server.stop(0);
    }

    private static void send(com.sun.net.httpserver.HttpExchange ex, int status, byte[] rec) throws IOException {
        ex.getResponseHeaders().add("Content-Type", RemoteMediaClean.RECORD_TYPE);
        ex.sendResponseHeaders(status, rec.length);
        try (OutputStream out = ex.getResponseBody()) {
            out.write(rec);
        }
    }

    private MediaClean client() {
        return MediaClean.connect(endpoint);
    }

    @Test
    void cleanReturnsDataReportAndFormat() {
        byte[] file = {9, 8, 7};
        Result r = client().clean(file, Options.defaults());
        assertArrayEquals(file, r.data());
        assertEquals("JPEG", r.format());
        assertEquals(List.of(new Finding("gps", "Exif/GPS", 3, "")), r.report().removed());
        assertEquals(List.of(new Finding("color_profile", "ICC", 1, "")), r.report().kept());
    }

    @Test
    void optionsAreSentAsQueryParameters() {
        Options o = Options.builder().removeHiddenContent(true).includeValues(true)
                .dropColorProfile(true).maxInputBytes(1000).timeout(Duration.ofSeconds(3)).build();
        client().clean(new byte[1], o);
        String q = lastQuery.get();
        assertTrue(q.contains("hidden=1"), q);
        assertTrue(q.contains("values=1"), q);
        assertTrue(q.contains("drop_profile=1"), q);
        assertTrue(q.contains("max_input=1000"), q);
        assertTrue(q.contains("timeout_ms=3000"), q);
    }

    @Test
    void defaultOptionsSendNoFlags() {
        client().clean(new byte[1], null);
        assertEquals("", lastQuery.get());
    }

    @Test
    void inspectUsesInspectPathAndReturnsReport() {
        handler = (q, body, ex) -> send(ex, 200, Records.start().u32(0).str("PNG").bytes(new byte[0])
                .u32(0).u32(0).build());
        Report rep = client().inspect(new byte[] {1}, Options.defaults());
        assertEquals("PNG", rep.format());
        assertEquals(List.of(), rep.removed());
    }

    @Test
    void unknownFormatNameIsPassedThrough() {
        handler = (q, body, ex) -> send(ex, 200, Records.okRecord("FORMAT_FROM_A_LATER_VERSION", body));
        assertEquals("FORMAT_FROM_A_LATER_VERSION", client().clean(new byte[] {1}, null).format());
    }

    @Test
    void refusalsMapToTheirOwnClasses() {
        assertRefusal(Wire.UNSUPPORTED, UnsupportedFormatException.class);
        assertRefusal(Wire.MALFORMED, MalformedFileException.class);
        assertRefusal(Wire.ENCRYPTED, EncryptedFileException.class);
        assertRefusal(Wire.LIMIT, LimitExceededException.class);
        assertRefusal(Wire.TIMEOUT, CleaningTimeoutException.class);
        assertRefusal(Wire.INTERNAL, MediaCleanException.class);
    }

    private void assertRefusal(int status, Class<? extends MediaCleanException> type) {
        handler = (q, body, ex) -> send(ex, 422, Records.errorRecord(status, "clean: test"));
        MediaCleanException e = assertThrows(MediaCleanException.class, () -> client().clean(new byte[] {1}, null));
        assertTrue(type.isInstance(e), "status " + status + " gave " + e.getClass());
    }

    @Test
    void oversizedInputIsRefusedWithoutSending() {
        Options o = Options.builder().maxInputBytes(4).build();
        assertThrows(LimitExceededException.class, () -> client().clean(new byte[5], o));
        assertEquals(0, requests.get());
    }

    @Test
    void nonRecordAnswerIsServiceUnavailable() {
        handler = (q, body, ex) -> {
            byte[] msg = "busy".getBytes(StandardCharsets.UTF_8);
            ex.sendResponseHeaders(503, msg.length);
            ex.getResponseBody().write(msg);
            ex.close();
        };
        assertThrows(ServiceUnavailableException.class, () -> client().clean(new byte[] {1}, null));
    }

    @Test
    void slowAnswerIsCleaningTimeout() {
        handler = (q, body, ex) -> {
            try {
                Thread.sleep(1500);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
            send(ex, 200, Records.okRecord("JPEG", body));
        };
        Options o = Options.builder().timeout(Duration.ofMillis(200)).build();
        assertThrows(CleaningTimeoutException.class, () -> client().clean(new byte[] {1}, o));
    }

    @Test
    void unreachableServiceIsServiceUnavailable() throws IOException {
        server.stop(0);
        assertThrows(ServiceUnavailableException.class, () -> client().clean(new byte[] {1}, null));
    }

    @Test
    void concurrentCallsAreBoundedAndExtraCallsFailFast() throws Exception {
        CountDownLatch inside = new CountDownLatch(2);
        CountDownLatch release = new CountDownLatch(1);
        handler = (q, body, ex) -> {
            inside.countDown();
            try {
                release.await();
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
            send(ex, 200, Records.okRecord("JPEG", body));
        };
        MediaClean c = new RemoteMediaClean(endpoint, 2, Duration.ofMillis(100), Duration.ofSeconds(5));
        Thread t1 = new Thread(() -> c.clean(new byte[] {1}, null));
        Thread t2 = new Thread(() -> c.clean(new byte[] {2}, null));
        t1.start();
        t2.start();
        assertTrue(inside.await(5, java.util.concurrent.TimeUnit.SECONDS));
        assertThrows(ServiceUnavailableException.class, () -> c.clean(new byte[] {3}, null));
        release.countDown();
        t1.join();
        t2.join();
    }

    @Test
    void optionsRejectNegativeLimitsAndZeroTimeout() {
        assertThrows(IllegalArgumentException.class, () -> Options.builder().maxInputBytes(-1));
        assertThrows(IllegalArgumentException.class, () -> Options.builder().timeout(Duration.ZERO));
        assertThrows(IllegalArgumentException.class, () -> new RemoteMediaClean(endpoint, 0, Duration.ofSeconds(5), Duration.ofSeconds(5)));
    }

    @Test
    void findingToStringHidesTheValue() {
        Finding f = new Finding("author", "Exif/Artist", 1, "Jane Example");
        assertFalse(f.toString().contains("Jane Example"));
    }

    private static void assertFalse(boolean b) {
        org.junit.jupiter.api.Assertions.assertFalse(b);
    }
}
