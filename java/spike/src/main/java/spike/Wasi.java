package spike;

import com.dylibso.chicory.runtime.*;
import com.dylibso.chicory.wasm.types.FunctionType;
import com.dylibso.chicory.wasm.types.ValType;
import java.util.ArrayList;
import java.util.List;

/**
 * Minimal host for the wasip1 imports the Go runtime uses. Nothing is given:
 * no arguments, no environment, a frozen clock, zero random bytes, no files,
 * and stdout/stderr are discarded.
 */
final class Wasi {
    static long TICKS;
    static final String MOD = "wasi_snapshot_preview1";
    static final ValType I32 = ValType.I32, I64 = ValType.I64;

    static ImportValues imports() {
        List<ImportFunction> fs = new ArrayList<>();
        fs.add(f("args_sizes_get", List.of(I32, I32), List.of(I32), (i, a) -> zeros(i, a[0], a[1])));
        fs.add(f("args_get", List.of(I32, I32), List.of(I32), (i, a) -> ret(0)));
        fs.add(f("environ_sizes_get", List.of(I32, I32), List.of(I32), (i, a) -> {
            String e = System.getProperty("env", "");
            i.memory().writeI32((int) a[0], e.isEmpty() ? 0 : 1); i.memory().writeI32((int) a[1], e.length() + 1); return ret(0); }));
        fs.add(f("environ_get", List.of(I32, I32), List.of(I32), (i, a) -> {
            String e = System.getProperty("env", "");
            if (e.isEmpty()) return ret(0);
            i.memory().writeI32((int) a[0], (int) a[1]);
            i.memory().write((int) a[1], (e + "\0").getBytes(java.nio.charset.StandardCharsets.UTF_8));
            return ret(0); }));
        fs.add(f("clock_time_get", List.of(I32, I64, I32), List.of(I32), (i, a) -> {
            // A call counter, not a clock: the Go runtime throws if nanotime is zero.
            i.memory().writeLong((int) a[2], 1_000_000_000L + 1000L * (++TICKS)); return ret(0); }));
        fs.add(f("random_get", List.of(I32, I32), List.of(I32), (i, a) -> {
            i.memory().write((int) a[0], new byte[(int) a[1]]); return ret(0); }));
        fs.add(f("fd_write", List.of(I32, I32, I32, I32), List.of(I32), (i, a) -> {
            long total = 0;
            for (int k = 0; k < (int) a[2]; k++) {
                int p = i.memory().readInt((int) a[1] + 8 * k), l = i.memory().readInt((int) a[1] + 8 * k + 4);
                total += l & 0xFFFFFFFFL;
                if (System.getenv("WASI_DEBUG") != null) System.err.write(i.memory().readBytes(p, l), 0, l);
            }
            i.memory().writeI32((int) a[3], (int) total); return ret(0); }));
        fs.add(f("proc_exit", List.of(I32), List.of(), (i, a) -> { throw new IllegalStateException("proc_exit " + a[0]); }));
        fs.add(f("sched_yield", List.of(), List.of(I32), (i, a) -> ret(0)));
        fs.add(f("poll_oneoff", List.of(I32, I32, I32, I32), List.of(I32), (i, a) -> { i.memory().writeI32((int) a[3], 0); return ret(0); }));
        fs.add(f("fd_fdstat_get", List.of(I32, I32), List.of(I32), (i, a) -> ret(8)));
        fs.add(f("fd_close", List.of(I32), List.of(I32), (i, a) -> ret(8)));
        fs.add(f("fd_fdstat_set_flags", List.of(I32, I32), List.of(I32), (i, a) -> ret(8)));
        fs.add(f("fd_seek", List.of(I32, I64, I32, I32), List.of(I32), (i, a) -> ret(8)));
        fs.add(f("fd_read", List.of(I32, I32, I32, I32), List.of(I32), (i, a) -> ret(8)));
        fs.add(f("fd_prestat_get", List.of(I32, I32), List.of(I32), (i, a) -> ret(8)));
        fs.add(f("fd_prestat_dir_name", List.of(I32, I32, I32), List.of(I32), (i, a) -> ret(8)));
        fs.add(f("path_open", List.of(I32, I32, I32, I32, I32, I64, I64, I32, I32), List.of(I32), (i, a) -> ret(44)));
        return ImportValues.builder().withFunctions(fs).build();
    }

    private static long[] ret(int v) { return new long[] {v}; }

    private static long[] zeros(Instance i, long p, long q) {
        i.memory().writeI32((int) p, 0); i.memory().writeI32((int) q, 0); return ret(0);
    }

    private static ImportFunction f(String name, List<ValType> p, List<ValType> r, WasmFunctionHandle h) {
        return new HostFunction(MOD, name, FunctionType.of(p, r), h);
    }
}
