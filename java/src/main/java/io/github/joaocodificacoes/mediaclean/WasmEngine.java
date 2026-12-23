package io.github.joaocodificacoes.mediaclean;

import com.dylibso.chicory.runtime.ExportFunction;
import com.dylibso.chicory.runtime.ImportValues;
import com.dylibso.chicory.runtime.Instance;
import com.dylibso.chicory.runtime.Memory;
import com.dylibso.chicory.wasm.WasmModule;
import com.dylibso.chicory.wasm.types.MemoryLimits;
import io.github.joaocodificacoes.mediaclean.internal.MediaCleanModule;

/**
 * Loads the cleaner module once and creates instances of it. An instance is one
 * copy of the module's memory and state, used by one thread at a time.
 */
final class WasmEngine {

    /** WebAssembly pages are 64 KiB. */
    static final int PAGE_BYTES = 65536;

    /** Flag bits of mc_run. They match cmd/mediaclean-wasm. */
    static final int FLAG_REMOVE_HIDDEN = 1;
    static final int FLAG_INCLUDE_VALUES = 2;
    static final int FLAG_DROP_COLOR_PROFILE = 4;

    private static final long ADDRESS_MASK = 0xFFFF_FFFFL;

    private final WasmModule module;
    private final ImportValues imports;
    private final int initialPages;
    private final int maxPages;

    /**
     * @param maxInstanceMemoryBytes the memory cap of every instance, in bytes
     */
    WasmEngine(long maxInstanceMemoryBytes) {
        this.module = MediaCleanModule.load();
        this.imports = Wasi.imports();
        this.initialPages = module.memorySection().orElseThrow().getMemory(0).limits().initialPages();
        this.maxPages = (int) (maxInstanceMemoryBytes / PAGE_BYTES);
        if (maxPages < initialPages) {
            throw new IllegalArgumentException("maxInstanceMemory must be at least " + (long) initialPages * PAGE_BYTES);
        }
    }

    /** The memory cap of one instance, in pages. */
    int maxPages() {
        return maxPages;
    }

    /** Creates an instance with the Go runtime initialised. */
    Session newSession() {
        Instance inst = Instance.builder(module)
                .withImportValues(imports)
                .withMemoryLimits(new MemoryLimits(initialPages, maxPages))
                .withMachineFactory(MediaCleanModule::create)
                .withInitialize(true)
                .build();
        inst.export("_initialize").apply();
        return new Session(inst);
    }

    /** A decoded meta record and, for a success, the cleaned bytes. */
    record Answer(Wire.Decoded meta, byte[] data) {
    }

    /** One instance and its exported functions. */
    static final class Session {

        private final Memory memory;
        private final ExportFunction alloc;
        private final ExportFunction run;
        private final ExportFunction dataAddress;

        private Session(Instance instance) {
            this.memory = instance.memory();
            this.alloc = instance.export("mc_alloc");
            this.run = instance.export("mc_run");
            this.dataAddress = instance.export("mc_data");
        }

        /** Pages the instance's memory holds now. Go does not give memory back, so this only grows. */
        int pages() {
            return memory.pages();
        }

        /**
         * Cleans one file: the input is copied into the module once, the meta
         * record is read, and the cleaned bytes are copied out once. A module trap
         * is thrown as the runtime's exception; the caller then discards the session.
         */
        Answer clean(byte[] input, int flags, long maxInput, long maxDecompressed,
                     int maxEntries, int maxDepth, long maxPixels) {
            int n = input.length;
            int in = (int) alloc.apply(Math.max(n, 1))[0];
            memory.write(in, input);
            long rec = run.apply(n, flags, maxInput, maxDecompressed, maxEntries, maxDepth, maxPixels)[0] & ADDRESS_MASK;
            int metaLen = memory.readInt((int) rec);
            Wire.Decoded meta = Wire.decodeMeta(memory.readBytes((int) rec, metaLen));
            if (meta.status() != Wire.OK) {
                return new Answer(meta, null);
            }
            long dataAt = dataAddress.apply()[0] & ADDRESS_MASK;
            return new Answer(meta, memory.readBytes((int) dataAt, Math.toIntExact(meta.dataLength())));
        }
    }
}
