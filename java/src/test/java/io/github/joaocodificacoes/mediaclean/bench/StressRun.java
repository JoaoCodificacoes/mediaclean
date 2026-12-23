package io.github.joaocodificacoes.mediaclean.bench;

import io.github.joaocodificacoes.mediaclean.MediaClean;
import io.github.joaocodificacoes.mediaclean.Options;
import io.github.joaocodificacoes.mediaclean.Result;
import java.lang.management.ManagementFactory;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.atomic.AtomicLong;

/**
 * Sustained load check, test scope: several threads share one in-process cleaner for
 * a fixed time and compare every result with the native CLI's output for the same
 * file. Usage: StressRun SECONDS THREADS FILE:EXPECTED_CLI_OUTPUT...
 * Exits with status 1 on any mismatch or unexpected failure.
 */
public final class StressRun {

    private StressRun() {
    }

    public static void main(String[] args) throws Exception {
        long seconds = Long.parseLong(args[0]);
        int threads = Integer.parseInt(args[1]);
        List<Path[]> pairs = new ArrayList<>();
        for (int i = 2; i < args.length; i++) {
            String[] p = args[i].split(":", 2);
            pairs.add(new Path[] {Path.of(p[0]), Path.of(p[1])});
        }
        List<byte[]> inputs = new ArrayList<>();
        List<byte[]> expected = new ArrayList<>();
        for (Path[] p : pairs) {
            inputs.add(Files.readAllBytes(p[0]));
            expected.add(Files.readAllBytes(p[1]));
        }
        AtomicLong ok = new AtomicLong();
        AtomicLong bad = new AtomicLong();
        AtomicLong failed = new AtomicLong();
        long deadline = System.nanoTime() + seconds * 1_000_000_000L;
        try (MediaClean mc = MediaClean.builder().poolSize(threads).build()) {
            List<Thread> workers = new ArrayList<>();
            for (int t = 0; t < threads; t++) {
                final int offset = t;
                Thread w = new Thread(() -> {
                    int k = offset;
                    while (System.nanoTime() < deadline) {
                        int idx = k % inputs.size();
                        k++;
                        try {
                            Result r = mc.clean(inputs.get(idx), Options.defaults());
                            if (Arrays.equals(r.data(), expected.get(idx))) {
                                ok.incrementAndGet();
                            } else {
                                bad.incrementAndGet();
                                System.err.println("MISMATCH " + pairs.get(idx)[0]);
                            }
                        } catch (RuntimeException e) {
                            failed.incrementAndGet();
                            System.err.println("FAILED " + pairs.get(idx)[0] + ": " + e);
                        }
                    }
                });
                workers.add(w);
                w.start();
            }
            for (Thread w : workers) {
                w.join();
            }
        }
        long heapMb = ManagementFactory.getMemoryMXBean().getHeapMemoryUsage().getMax() >> 20;
        System.out.printf("threads=%d seconds=%d ok=%d mismatched=%d failed=%d heap_max_mib=%d%n",
                threads, seconds, ok.get(), bad.get(), failed.get(), heapMb);
        if (bad.get() != 0 || failed.get() != 0) {
            System.exit(1);
        }
    }
}
