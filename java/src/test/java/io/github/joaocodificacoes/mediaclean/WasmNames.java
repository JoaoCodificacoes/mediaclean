package io.github.joaocodificacoes.mediaclean;

import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.HashMap;
import java.util.Map;

/** Reads function names from a wasm file's "name" section: Go name to wasm function index. */
final class WasmNames {

    private WasmNames() {
    }

    static Map<String, Integer> functionIndexes(Path wasm) throws IOException {
        ByteBuffer b = ByteBuffer.wrap(Files.readAllBytes(wasm));
        b.position(8);
        Map<String, Integer> out = new HashMap<>();
        while (b.hasRemaining()) {
            int id = b.get() & 0xFF;
            int size = (int) leb(b);
            int end = b.position() + size;
            if (id == 0) {
                String name = str(b);
                if (name.equals("name")) {
                    while (b.position() < end) {
                        int sub = b.get() & 0xFF;
                        int subSize = (int) leb(b);
                        int subEnd = b.position() + subSize;
                        if (sub == 1) {
                            long n = leb(b);
                            for (long i = 0; i < n; i++) {
                                int idx = (int) leb(b);
                                out.put(str(b), idx);
                            }
                        }
                        b.position(subEnd);
                    }
                }
            }
            b.position(end);
        }
        return out;
    }

    private static long leb(ByteBuffer b) {
        long r = 0;
        int shift = 0;
        while (true) {
            int c = b.get() & 0xFF;
            r |= (long) (c & 0x7F) << shift;
            if (c < 0x80) {
                return r;
            }
            shift += 7;
        }
    }

    private static String str(ByteBuffer b) {
        int n = (int) leb(b);
        byte[] s = new byte[n];
        b.get(s);
        return new String(s, java.nio.charset.StandardCharsets.UTF_8);
    }
}
