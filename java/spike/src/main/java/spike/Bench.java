package spike;

import com.dylibso.chicory.runtime.Instance;
import java.lang.management.*;
import java.nio.file.*;
import java.util.*;
import java.util.concurrent.*;

public final class Bench {
    static long peakHeap() {
        long s = 0;
        for (MemoryPoolMXBean p : ManagementFactory.getMemoryPoolMXBeans())
            if (p.getType() == MemoryType.HEAP) s += p.getPeakUsage().getUsed();
        return s;
    }

    static double ms(long ns) { return ns / 1e6; }

    public static void main(String[] a) throws Exception {
        String mode = a[0];
        byte[] wasm = Files.readAllBytes(Path.of(a[1]));
        boolean compiled = a[2].equals("1");
        byte[] data = Files.readAllBytes(Path.of(a[3]));
        int flags = a.length > 4 && a[4].contains("h") ? 1 : 0;
        switch (mode) {
            case "cold" -> {
                long t0 = System.nanoTime();
                Engine e = new Engine(wasm, compiled);
                long t1 = System.nanoTime();
                Instance inst = e.newInstance(compiled);
                long t2 = System.nanoTime();
                Engine.Out o = Engine.clean(inst, data, flags, 0);
                long t3 = System.nanoTime();
                System.out.printf("cold parse_ms=%.1f instance_ms=%.1f first_call_ms=%.1f total_ms=%.1f status=%d bytes=%d peak_heap_mb=%.1f%n",
                    ms(t1 - t0), ms(t2 - t1), ms(t3 - t2), ms(t3 - t0), o.status, o.data == null ? -1 : o.data.length, peakHeap() / 1048576.0);
            }
            case "warm" -> {
                int n = Integer.parseInt(a[5]);
                Engine e = new Engine(wasm, compiled);
                Instance inst = e.newInstance(compiled);
                Engine.clean(inst, data, flags, 0);
                List<Double> ts = new ArrayList<>();
                for (int i = 0; i < n; i++) {
                    long t = System.nanoTime();
                    Engine.clean(inst, data, flags, 0);
                    ts.add(ms(System.nanoTime() - t));
                }
                Collections.sort(ts);
                System.out.printf("warm n=%d median_ms=%.1f p95_ms=%.1f min_ms=%.1f peak_heap_mb=%.1f wasm_pages=%d%n",
                    n, ts.get(n / 2), ts.get(Math.min(n - 1, (int) (n * 0.95))), ts.get(0), peakHeap() / 1048576.0, inst.memory().pages());
            }
            case "conc" -> {
                int threads = Integer.parseInt(a[5]);
                int calls = Integer.parseInt(a[6]);
                Engine e = new Engine(wasm, compiled);
                BlockingQueue<Instance> pool = new ArrayBlockingQueue<>(threads);
                for (int i = 0; i < threads; i++) pool.add(e.newInstance(compiled));
                ExecutorService ex = Executors.newFixedThreadPool(threads);
                List<Future<Double>> fs = new ArrayList<>();
                long t0 = System.nanoTime();
                for (int i = 0; i < calls; i++) fs.add(ex.submit(() -> {
                    Instance inst = pool.take();
                    try {
                        long t = System.nanoTime();
                        Engine.clean(inst, data, flags, 0);
                        return ms(System.nanoTime() - t);
                    } finally { pool.put(inst); }
                }));
                List<Double> ts = new ArrayList<>();
                for (Future<Double> f : fs) ts.add(f.get());
                double total = ms(System.nanoTime() - t0);
                ex.shutdown();
                Collections.sort(ts);
                System.out.printf("conc threads=%d calls=%d total_ms=%.1f per_call_median_ms=%.1f p95_ms=%.1f peak_heap_mb=%.1f%n",
                    threads, calls, total, ts.get(calls / 2), ts.get((int) (calls * 0.95)), peakHeap() / 1048576.0);
            }
            case "timeout" -> {
                long limitMs = Long.parseLong(a[5]);
                Engine e = new Engine(wasm, compiled);
                Instance inst = e.newInstance(compiled);
                ExecutorService ex = Executors.newSingleThreadExecutor();
                Future<?> f = ex.submit(() -> Engine.clean(inst, data, flags, 0));
                long t0 = System.nanoTime();
                try {
                    f.get(limitMs, TimeUnit.MILLISECONDS);
                    System.out.println("timeout: finished in time");
                } catch (TimeoutException te) {
                    f.cancel(true);
                    System.out.printf("timeout: fired at %d ms", limitMs);
                    try { f.get(60, TimeUnit.SECONDS); } catch (Exception ignored) { }
                    System.out.printf(" thread_stopped_after_ms=%.1f%n", ms(System.nanoTime() - t0) - limitMs);
                }
                ex.shutdownNow();
            }
            case "hostile" -> {
                // a[3] is the hostile file, a[5] the good file; same instance for both
                byte[] good = Files.readAllBytes(Path.of(a[5]));
                Engine e = new Engine(wasm, compiled);
                Instance inst = e.newInstance(compiled);
                try {
                    Engine.Out h = Engine.clean(inst, data, flags, 0);
                    System.out.printf("hostile status=%d code=%d msg=%s%n", h.status, h.code, h.message);
                } catch (Exception ex2) {
                    System.out.println("hostile trapped: " + ex2.getClass().getSimpleName());
                    inst = e.newInstance(compiled);
                }
                Engine.Out g = Engine.clean(inst, good, flags, 0);
                System.out.printf("good status=%d code=%d format=%s bytes=%d%n", g.status, g.code, g.format, g.data == null ? -1 : g.data.length);
                if (g.data != null) Files.write(Path.of(a[6]), g.data);
            }
            default -> throw new IllegalArgumentException(mode);
        }
    }
}
