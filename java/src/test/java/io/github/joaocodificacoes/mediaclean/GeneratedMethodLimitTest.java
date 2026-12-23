package io.github.joaocodificacoes.mediaclean;

import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assertions.fail;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.junit.jupiter.api.Test;

/**
 * Every Go function of the cleaner must compile to one JVM method of at most 64 KB,
 * the JVM's hard limit. The build itself stops on a larger one. This test guards
 * that setting: if the build is ever changed to run such functions interpreted,
 * which is far slower, it fails with their names.
 *
 * <p>The rule and its reason are in java/README.md, section "Method size".
 */
class GeneratedMethodLimitTest {

    /** The JVM's limit on the bytecode of one method. */
    static final int JVM_METHOD_LIMIT = 65_535;

    private static final Pattern METHOD = Pattern.compile("\\sfunc_(\\d+)\\(");

    private static final String CLASS_PREFIX = "io/github/joaocodificacoes/mediaclean/internal/MediaCleanModuleMachineFuncGroup_";

    @Test
    void everyGoFunctionFitsOneJvmMethod() throws Exception {
        String property = System.getProperty("mediaclean.wasm");
        assertTrue(property != null, "the build must set mediaclean.wasm");
        Path wasm = Path.of(property);
        assertTrue(Files.isRegularFile(wasm), "missing " + wasm);
        Map<String, Integer> indexes = WasmNames.functionIndexes(wasm);
        Map<String, Integer> sizes = new java.util.HashMap<>();
        for (int group = 0; Files.exists(classFile(group)); group++) {
            sizes.putAll(ClassCodeSize.codeLengths(CLASS_PREFIX + group + ".class"));
        }
        Set<Integer> interpreted = interpretedFunctions();
        List<String> tooLarge = new ArrayList<>();
        List<String> fellBack = new ArrayList<>();
        for (Map.Entry<String, Integer> e : indexes.entrySet()) {
            Integer size = sizes.get("func_" + e.getValue());
            if (interpreted.contains(e.getValue())) {
                fellBack.add(e.getKey());
            } else if (size != null && size > JVM_METHOD_LIMIT) {
                tooLarge.add(e.getKey() + " (" + size + " bytes)");
            }
        }
        if (!tooLarge.isEmpty() || !fellBack.isEmpty()) {
            fail("Go functions over the 64 KB JVM method limit: " + tooLarge
                    + (fellBack.isEmpty() ? "" : "; these fell back to the interpreter, which is too slow: " + fellBack)
                    + ". Move code out of these functions. The rule and why it exists: java/README.md, section \"Method size\".");
        }
    }

    /**
     * Indexes of the functions the Chicory compiler did not compile: each such
     * method is a stub that passes its own index (sipush) to the interpreter
     * (invokestatic callIndirect). Reads javap output, which every JDK ships.
     */
    static Set<Integer> interpretedFunctions() throws Exception {
        Set<Integer> out = new HashSet<>();
        Path classes = Path.of("target", "classes");
        for (int group = 0; Files.exists(classFile(group)); group++) {
            String className = (CLASS_PREFIX + group).replace('/', '.');
            Process p = new ProcessBuilder("javap", "-p", "-c", "-cp", classes.toString(), className)
                    .redirectErrorStream(true).start();
            int current = -1;
            int lastPush = -1;
            try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream(), StandardCharsets.UTF_8))) {
                String line;
                while ((line = r.readLine()) != null) {
                    Matcher m = METHOD.matcher(line);
                    if (m.find()) {
                        current = Integer.parseInt(m.group(1));
                        lastPush = -1;
                    } else if (line.contains("sipush")) {
                        lastPush = Integer.parseInt(line.substring(line.indexOf("sipush") + 6).trim().split("\\s+")[0]);
                    } else if (line.contains("callIndirect") && current >= 0 && lastPush == current) {
                        out.add(current);
                    }
                }
            }
            p.waitFor();
        }
        return out;
    }

    private static Path classFile(int group) {
        return Path.of("target", "classes", CLASS_PREFIX.replace('/', java.io.File.separatorChar) + group + ".class");
    }
}
