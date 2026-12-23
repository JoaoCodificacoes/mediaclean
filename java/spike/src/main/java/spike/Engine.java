package spike;

import com.dylibso.chicory.compiler.MachineFactoryCompiler;
import com.dylibso.chicory.runtime.*;
import com.dylibso.chicory.wasm.Parser;
import com.dylibso.chicory.wasm.WasmModule;
import com.dylibso.chicory.wasm.types.FunctionType;
import com.dylibso.chicory.wasm.types.MemoryLimits;
import com.dylibso.chicory.wasm.types.ValType;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.function.Function;

/** Spike engine: one parsed module, many instances. */
public final class Engine {
    static final boolean AOT = Boolean.getBoolean("aot");
    static final int MAX_PAGES = 16384; // 1 GiB per instance
    final WasmModule module;
    final Function<Instance, Machine> machine;
    final ImportValues imports;

    public static final class Out {
        public int status; public int code; public String message;
        public String format; public byte[] data; public int removed; public int kept;
        public String reportText;
    }

    public Engine(byte[] wasm, boolean compiled) {
        this.module = AOT ? spike.gen.Mediaclean.load() : Parser.parse(wasm);
        this.machine = AOT ? spike.gen.Mediaclean::create : (compiled ? MachineFactoryCompiler.compile(module) : null);
        this.imports = Wasi.imports();
    }

    /** Creates an instance with its Go runtime initialised. */
    public Instance newInstance(boolean compiled) {
        Instance.Builder b = Instance.builder(module)
            .withImportValues(imports)
            .withMemoryLimits(new MemoryLimits(module.memorySection().get().getMemory(0).limits().initialPages(), MAX_PAGES))
            .withInitialize(true);
        if (compiled || AOT) b.withMachineFactory(machine);
        Instance inst = b.build();
        inst.export("_initialize").apply();
        return inst;
    }

    /** Cleans data in an instance. Throws on a trap. */
    public static Out clean(Instance inst, byte[] data, int flags, long maxInput) {
        ExportFunction alloc = inst.export("mc_alloc");
        ExportFunction run = inst.export("mc_run");
        int n = data.length;
        int in = (int) alloc.apply(n)[0];
        if (n > 0) inst.memory().write(in, data);
        long ptr = run.apply(n, flags, maxInput, 64L << 20, 100000, 32, 100_000_000L)[0] & 0xFFFFFFFFL;
        int total = inst.memory().readInt((int) ptr);
        byte[] rec = inst.memory().readBytes((int) ptr + 4, total - 4);
        return decode(rec);
    }

    static Out decode(byte[] rec) {
        java.nio.ByteBuffer b = java.nio.ByteBuffer.wrap(rec).order(java.nio.ByteOrder.LITTLE_ENDIAN);
        Out o = new Out();
        o.code = b.getInt();
        o.status = o.code;
        if (o.code != 0) { o.message = str(b); return o; }
        o.format = str(b);
        int dl = b.getInt(); o.data = new byte[dl]; b.get(o.data);
        o.removed = b.getInt();
        for (int i = 0; i < o.removed; i++) { skipFinding(b); }
        o.kept = b.getInt();
        for (int i = 0; i < o.kept; i++) { skipFinding(b); }
        return o;
    }

    static void skipFinding(java.nio.ByteBuffer b) { str(b); str(b); b.getInt(); str(b); }

    static String str(java.nio.ByteBuffer b) {
        int n = b.getInt(); byte[] s = new byte[n]; b.get(s);
        return new String(s, StandardCharsets.UTF_8);
    }
}
