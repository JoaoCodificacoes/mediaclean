package io.github.joaocodificacoes.mediaclean;

import com.dylibso.chicory.runtime.HostFunction;
import com.dylibso.chicory.runtime.ImportFunction;
import com.dylibso.chicory.runtime.ImportValues;
import com.dylibso.chicory.runtime.Memory;
import com.dylibso.chicory.runtime.Instance;
import com.dylibso.chicory.runtime.WasmFunctionHandle;
import com.dylibso.chicory.wasm.types.FunctionType;
import com.dylibso.chicory.wasm.types.ValType;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.atomic.AtomicLong;
import java.util.zip.CRC32;

/**
 * The part of WASI that the Go runtime calls, and nothing more. The module gets:
 *
 * <ul>
 *   <li>no arguments and no environment variables;</li>
 *   <li>no preopened directories: every file call fails with EBADF;</li>
 *   <li>no network: there is no socket call at all;</li>
 *   <li>no clock: time reads return a counter that only moves forward, which
 *       is enough for the Go scheduler and tells the module nothing about the wall clock;</li>
 *   <li>zero bytes for random numbers, so the output never depends on chance;</li>
 *   <li>no output: writes to stdout and stderr are discarded.</li>
 * </ul>
 *
 * <p>Two host functions outside WASI are provided, both reading only the module's own
 * memory: {@code mediaclean.crc32}, the CRC-32 of a byte range, computed by {@link CRC32};
 * and {@code mediaclean.scan_ff}, the next candidate of a JPEG entropy scan (see
 * {@link ScanFinder}).
 *
 * <p>A call that is not in this list traps at link time, so the module cannot use
 * a capability that was not granted here.
 */
final class Wasi {

    static final String MODULE = "wasi_snapshot_preview1";

    /** errno for a bad file descriptor. */
    private static final long EBADF = 8;
    /** errno for "not supported". */
    private static final long ENOTSUP = 58;

    private static final ValType I32 = ValType.I32;
    private static final ValType I64 = ValType.I64;

    private Wasi() {
    }

    /** Returns a fresh set of host functions. Each engine builds its own. */
    static ImportValues imports() {
        List<ImportFunction> fs = new ArrayList<>();
        fs.add(fn("args_sizes_get", List.of(I32, I32), List.of(I32), (i, a) -> zeroCounts(i, a[0], a[1])));
        fs.add(fn("args_get", List.of(I32, I32), List.of(I32), (i, a) -> ok()));
        fs.add(fn("environ_sizes_get", List.of(I32, I32), List.of(I32), (i, a) -> zeroCounts(i, a[0], a[1])));
        fs.add(fn("environ_get", List.of(I32, I32), List.of(I32), (i, a) -> ok()));
        AtomicLong clock = new AtomicLong();
        fs.add(fn("clock_time_get", List.of(I32, I64, I32), List.of(I32), (i, a) -> clock(i, a, clock)));
        fs.add(fn("random_get", List.of(I32, I32), List.of(I32), (i, a) -> {
            i.memory().write((int) a[0], new byte[(int) a[1]]);
            return ok();
        }));
        fs.add(fn("fd_write", List.of(I32, I32, I32, I32), List.of(I32), Wasi::discardWrite));
        fs.add(fn("proc_exit", List.of(I32), List.of(), (i, a) -> {
            throw new IllegalStateException("the cleaner called exit with status " + a[0]);
        }));
        fs.add(fn("sched_yield", List.of(), List.of(I32), (i, a) -> ok()));
        fs.add(new HostFunction("mediaclean", "scan_ff", FunctionType.of(List.of(I32, I32), List.of(I32)), (i, a) -> {
            int ptr = (int) a[0];
            int n = (int) a[1];
            Memory mem = i.memory();
            return new long[] {ScanFinder.find((off, len) -> mem.readBytes(ptr + off, len), 0, n, ScanFinder.CHUNK)};
        }));
        fs.add(new HostFunction("mediaclean", "crc32", FunctionType.of(List.of(I32, I32), List.of(I32)), (i, a) -> {
            CRC32 crc = new CRC32();
            crc.update(i.memory().readBytes((int) a[0], (int) a[1]));
            return new long[] {crc.getValue()};
        }));
        fs.add(fn("poll_oneoff", List.of(I32, I32, I32, I32), List.of(I32), (i, a) -> {
            i.memory().writeI32((int) a[3], 0);
            return ok();
        }));
        for (String name : List.of("fd_close", "fd_fdstat_set_flags", "fd_prestat_get", "fd_prestat_dir_name",
                "fd_fdstat_get", "fd_read")) {
            fs.add(fn(name, fdParams(name), List.of(I32), (i, a) -> ret(EBADF)));
        }
        fs.add(fn("fd_seek", List.of(I32, I64, I32, I32), List.of(I32), (i, a) -> ret(EBADF)));
        fs.add(fn("path_open", List.of(I32, I32, I32, I32, I32, I64, I64, I32, I32), List.of(I32),
                (i, a) -> ret(ENOTSUP)));
        return ImportValues.builder().withFunctions(fs).build();
    }

    private static List<ValType> fdParams(String name) {
        return switch (name) {
            case "fd_close" -> List.of(I32);
            case "fd_fdstat_set_flags", "fd_fdstat_get", "fd_prestat_get" -> List.of(I32, I32);
            case "fd_prestat_dir_name" -> List.of(I32, I32, I32);
            case "fd_read" -> List.of(I32, I32, I32, I32);
            default -> List.of(I32, I32);
        };
    }

    /** A counter, not a clock: the Go runtime fails if the time is zero, and nothing here measures real time. */
    private static long[] clock(Instance i, long[] a, AtomicLong counter) {
        i.memory().writeLong((int) a[2], 1_000_000_000L + counter.addAndGet(1000L));
        return ok();
    }

    /** The module could not get a block of memory within its cap. The instance is of no more use. */
    static final class OutOfMemoryCap extends RuntimeException {
        private static final long serialVersionUID = 1L;

        OutOfMemoryCap() {
            super("the Go runtime is out of memory");
        }
    }

    /**
     * Discards what the module writes. The Go runtime writes only when it is about to stop;
     * its message is the one sign that the reason is memory, as the trap after it does not say so.
     */
    private static long[] discardWrite(Instance i, long[] a) {
        long total = 0;
        for (int k = 0; k < (int) a[2]; k++) {
            int part = (int) a[1] + 8 * k;
            int length = i.memory().readInt(part + 4);
            String text = i.memory().readString(i.memory().readInt(part), Math.min(length, 256));
            if (text.contains("out of memory")) {
                throw new OutOfMemoryCap();
            }
            total += Integer.toUnsignedLong(length);
        }
        i.memory().writeI32((int) a[3], (int) total);
        return ok();
    }

    private static long[] zeroCounts(Instance i, long countPtr, long sizePtr) {
        i.memory().writeI32((int) countPtr, 0);
        i.memory().writeI32((int) sizePtr, 0);
        return ok();
    }

    private static long[] ok() {
        return ret(0);
    }

    private static long[] ret(long errno) {
        return new long[] {errno};
    }

    private static ImportFunction fn(String name, List<ValType> params, List<ValType> results, WasmFunctionHandle h) {
        return new HostFunction(MODULE, name, FunctionType.of(params, results), h);
    }
}
