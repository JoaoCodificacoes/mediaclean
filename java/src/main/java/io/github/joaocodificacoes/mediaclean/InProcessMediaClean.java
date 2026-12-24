package io.github.joaocodificacoes.mediaclean;

import com.dylibso.chicory.runtime.ChicoryInterruptedException;
import java.time.Duration;
import java.util.concurrent.ArrayBlockingQueue;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.ScheduledThreadPoolExecutor;
import java.util.concurrent.TimeUnit;

/**
 * The in-process {@link MediaClean}. A bounded pool of module instances runs the
 * cleaning. Every call is bounded in three ways:
 *
 * <ul>
 *   <li>time: a watchdog interrupts the calling thread when the budget runs out;
 *       the module checks for interruption and stops;</li>
 *   <li>memory: each instance has a cap, and the input must fit the cap before it is copied;</li>
 *   <li>instances: an instance that trapped, timed out, ran out of memory, or grew past
 *       its recycle point is dropped, and a new one is made on the next call.</li>
 * </ul>
 */
final class InProcessMediaClean implements MediaClean {

    /** Default memory cap of one instance: 256 MiB. */
    static final long DEFAULT_MAX_INSTANCE_MEMORY = 256L << 20;
    /** Smallest allowed cap: 8 MiB. The module's own initial memory is about 3 MiB. */
    static final long MIN_INSTANCE_MEMORY = 8L << 20;
    /** Largest allowed cap: 2 GiB. */
    static final long MAX_INSTANCE_MEMORY = 2048L << 20;

    /** Calls one instance may serve before it is replaced, whatever its memory. */
    private static final int RECYCLE_AFTER_CALLS = 64;

    /** An instance is replaced once its memory passes this fraction of its cap. */
    private static final double RECYCLE_AT = 0.75;

    /**
     * Memory a call needs beyond the module's own, per input byte: the input copy,
     * the output and the buffers the cleaner builds in between.
     */
    private static final int MEMORY_PER_INPUT_BYTE = 4;

    private final WasmEngine engine;
    private final BlockingQueue<Slot> free;
    private final long maxInstanceBytes;
    private final long recyclePages;
    private final Duration acquireTimeout;
    private final ScheduledThreadPoolExecutor watchdog;
    private volatile boolean closed;

    /** A place in the pool. It holds an instance, or nothing until the first call. */
    private static final class Slot {
        WasmEngine.Session session;
        int calls;
    }

    /** The watchdog's state for one call. */
    private static final class Guard {
        final Thread thread;
        ScheduledFuture<?> future;
        boolean done;
        boolean fired;

        Guard(Thread thread) {
            this.thread = thread;
        }
    }

    InProcessMediaClean(int poolSize, long maxInstanceBytes, Duration acquireTimeout) {
        this.maxInstanceBytes = maxInstanceBytes;
        this.engine = new WasmEngine(maxInstanceBytes);
        this.recyclePages = (long) (engine.maxPages() * RECYCLE_AT);
        this.acquireTimeout = acquireTimeout;
        this.free = new ArrayBlockingQueue<>(poolSize);
        for (int i = 0; i < poolSize; i++) {
            free.add(new Slot());
        }
        this.watchdog = new ScheduledThreadPoolExecutor(1, r -> {
            Thread t = new Thread(r, "mediaclean-watchdog");
            t.setDaemon(true);
            return t;
        });
        this.watchdog.setRemoveOnCancelPolicy(true);
        this.watchdog.setKeepAliveTime(1, TimeUnit.SECONDS);
        this.watchdog.allowCoreThreadTimeOut(true);
    }

    @Override
    public Result clean(byte[] data, Options options) {
        WasmEngine.Answer a = execute(data, options);
        Wire.Decoded d = a.meta();
        if (d.status() != Wire.OK) {
            throw refusal(d);
        }
        return new Result(d.format(), a.data(), new Report(d.format(), d.removed(), d.kept()));
    }

    @Override
    public Report inspect(byte[] data, Options options) {
        WasmEngine.Answer a = execute(data, options);
        Wire.Decoded d = a.meta();
        if (d.status() != Wire.OK) {
            throw refusal(d);
        }
        return new Report(d.format(), d.removed(), d.kept());
    }

    @Override
    public void close() {
        closed = true;
        watchdog.shutdownNow();
        Slot s;
        while ((s = free.poll()) != null) {
            s.session = null;
        }
    }

    /** Runs one call and returns its answer; refusals are mapped by the caller. */
    private WasmEngine.Answer execute(byte[] data, Options options) {
        ensureOpen();
        Options o = options == null ? Options.defaults() : options;
        long inputLimit = o.maxInputBytes() > 0 ? o.maxInputBytes() : Options.DEFAULT_MAX_INPUT_BYTES;
        if (data.length > inputLimit) {
            throw new LimitExceededException("input is " + data.length + " bytes, limit is " + inputLimit);
        }
        long need = (long) data.length * MEMORY_PER_INPUT_BYTE;
        if (need > maxInstanceBytes) {
            throw new LimitExceededException("input of " + data.length + " bytes needs about " + need
                    + " bytes of cleaner memory; the cap is " + maxInstanceBytes);
        }
        Slot slot = acquire();
        Guard guard = arm(o.timeout() != null ? o.timeout() : Options.DEFAULT_TIMEOUT);
        boolean keep = false;
        try {
            if (slot.session == null) {
                slot.session = engine.newSession();
                slot.calls = 0;
            }
            WasmEngine.Answer a = slot.session.clean(data, flags(o), inputLimit,
                    o.maxDecompressedBytes(), o.maxEntries(), o.maxDepth(), o.maxPixels());
            slot.calls++;
            keep = a.meta().status() != Wire.INTERNAL
                    && slot.session.pages() < recyclePages
                    && slot.calls < RECYCLE_AFTER_CALLS;
            return a;
        } catch (OutOfMemoryError e) {
            throw new LimitExceededException("the JVM has too little heap for this cleaner; "
                    + "lower the pool size or the instance memory cap", e);
        } catch (RuntimeException e) {
            throw translate(e, guard, slot);
        } finally {
            if (disarm(guard)) {
                Thread.interrupted();
            }
            release(slot, keep);
        }
    }

    private RuntimeException translate(RuntimeException e, Guard guard, Slot slot) {
        if (guard.fired) {
            return new CleaningTimeoutException("the time budget ran out and the work was stopped", e);
        }
        if (e instanceof ChicoryInterruptedException || Thread.currentThread().isInterrupted()) {
            Thread.currentThread().interrupt();
            return new MediaCleanException("the calling thread was interrupted; the work was stopped", e);
        }
        if (e instanceof Wasi.OutOfMemoryCap || slot.session != null && slot.session.pages() >= engine.maxPages() - 64) {
            return new LimitExceededException("the cleaner ran out of its memory cap of " + maxInstanceBytes + " bytes", e);
        }
        return new MediaCleanException("the cleaner failed inside the module", e);
    }

    private static MediaCleanException refusal(Wire.Decoded d) {
        return switch (d.status()) {
            case Wire.UNSUPPORTED -> new UnsupportedFormatException(d.message());
            case Wire.MALFORMED -> new MalformedFileException(d.message());
            case Wire.ENCRYPTED -> new EncryptedFileException(d.message());
            case Wire.LIMIT -> new LimitExceededException(d.message());
            case Wire.TIMEOUT -> new CleaningTimeoutException(d.message());
            default -> new MediaCleanException("the cleaner failed: " + d.message());
        };
    }

    private static int flags(Options o) {
        int f = 0;
        if (o.removeHiddenContent()) {
            f |= WasmEngine.FLAG_REMOVE_HIDDEN;
        }
        if (o.includeValues()) {
            f |= WasmEngine.FLAG_INCLUDE_VALUES;
        }
        if (o.dropColorProfile()) {
            f |= WasmEngine.FLAG_DROP_COLOR_PROFILE;
        }
        return f;
    }

    private void release(Slot slot, boolean keep) {
        if (!keep || closed) {
            slot.session = null;
            slot.calls = 0;
        }
        free.add(slot);
    }

    private Slot acquire() {
        try {
            Slot s = free.poll(acquireTimeout.toNanos(), TimeUnit.NANOSECONDS);
            if (s == null) {
                throw new CleanerBusyException("every cleaner in the pool stayed busy for " + acquireTimeout);
            }
            return s;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new CleanerBusyException("interrupted while waiting for a cleaner");
        }
    }

    private Guard arm(Duration budget) {
        Guard g = new Guard(Thread.currentThread());
        try {
            g.future = watchdog.schedule(() -> {
                synchronized (g) {
                    if (!g.done) {
                        g.fired = true;
                        g.thread.interrupt();
                    }
                }
            }, budget.toNanos(), TimeUnit.NANOSECONDS);
        } catch (RejectedExecutionException e) {
            throw new IllegalStateException("this MediaClean is closed", e);
        }
        return g;
    }

    /** Stops the watchdog for this call. Returns true if it had fired, so the interrupt must be cleared. */
    private static boolean disarm(Guard g) {
        synchronized (g) {
            g.done = true;
            g.future.cancel(false);
            return g.fired;
        }
    }

    private void ensureOpen() {
        if (closed) {
            throw new IllegalStateException("this MediaClean is closed");
        }
    }
}
