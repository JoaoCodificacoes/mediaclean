package io.github.joaocodificacoes.mediaclean;

import java.lang.management.ManagementFactory;
import java.lang.management.MemoryPoolMXBean;
import java.lang.management.MemoryType;
import java.nio.file.Files;
import java.nio.file.Path;

/**
 * Measurement helper, not part of the package. Cleans one file once in a fresh
 * JVM and prints the peak heap in use, the instance's memory in pages, and the
 * time. Usage: SizingProbe FILE INSTANCE_CAP_MIB
 */
public final class SizingProbe {

    private SizingProbe() {
    }

    public static void main(String[] args) throws Exception {
        byte[] in = Files.readAllBytes(Path.of(args[0]));
        long cap = Long.parseLong(args[1]) << 20;
        long t0 = System.nanoTime();
        WasmEngine engine = new WasmEngine(cap);
        WasmEngine.Session s = engine.newSession();
        long t1 = System.nanoTime();
        WasmEngine.Answer a = s.clean(in, WasmEngine.FLAG_REMOVE_HIDDEN, Options.MAX_INPUT_BYTES_LIMIT,
                Options.MAX_DECOMPRESSED_LIMIT, Options.MAX_ENTRIES_LIMIT, Options.MAX_DEPTH_LIMIT,
                Options.MAX_PIXELS_LIMIT);
        long t2 = System.nanoTime();
        long heapPeak = 0;
        for (MemoryPoolMXBean p : ManagementFactory.getMemoryPoolMXBeans()) {
            if (p.getType() == MemoryType.HEAP) {
                heapPeak += p.getPeakUsage().getUsed();
            }
        }
        System.out.printf("size_mib=%.1f status=%d instance_pages=%d instance_mib=%d heap_peak_mib=%d "
                        + "instance_ms=%.0f clean_ms=%.0f out_bytes=%d%n",
                in.length / 1048576.0, a.meta().status(), s.pages(), (long) s.pages() * 64 / 1024,
                heapPeak >> 20, (t1 - t0) / 1e6, (t2 - t1) / 1e6,
                a.data() == null ? 0 : a.data().length);
    }
}
