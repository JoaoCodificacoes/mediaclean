package io.github.joaocodificacoes.mediaclean;

import java.nio.file.Path;
import java.util.Map;

/** Throwaway: prints the bytecode size of each Go function from the cleaner module. */
public final class HotMethodSizes {
    public static void main(String[] a) throws Exception {
        Map<String, Integer> idx = WasmNames.functionIndexes(Path.of(a[0]));
        for (Map.Entry<String, Integer> e : idx.entrySet()) {
            if (!e.getKey().contains(a[1])) continue;
            int i = e.getValue();
            for (String g : new String[] {"MediaCleanModuleMachineFuncGroup_0", "MediaCleanModuleMachineFuncGroup_1", "MediaCleanModuleMachineFuncGroup_2", "MediaCleanModuleMachineFuncGroup_3", "MediaCleanModuleMachineFuncGroup_4", "MediaCleanModuleMachineFuncGroup_5"}) {
                var r = ClassCodeSize.codeLength("io/github/joaocodificacoes/mediaclean/internal/" + g + ".class", "func_" + i);
                if (r.isPresent()) System.out.println(r.get() + " " + e.getKey() + " (" + g + " func_" + i + ")");
            }
        }
    }
}
