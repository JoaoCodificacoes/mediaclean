package io.github.joaocodificacoes.mediaclean;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Arrays;

/**
 * Gate helper, not part of the package. For each file given, it writes what the
 * client returns: the cleaned bytes and a JSON report in the CLI's shape, or the
 * name of the exception it threw. scripts/gate_cli.py compares the output with the
 * native mediaclean command.
 *
 * <p>It runs the in-process cleaner with the CLI's limits (input up to 256 MiB, cap
 * 2 GiB per instance), so that the only difference left is the cleaner itself.
 *
 * <p>Usage: CliGate OUT_DIR FILE...
 */
public final class CliGate {

    private CliGate() {
    }

    public static void main(String[] args) throws IOException {
        Path out = Path.of(args[0]);
        Files.createDirectories(out);
        Options cliLimits = Options.builder().maxInputBytes(Options.MAX_INPUT_BYTES_LIMIT).build();
        MediaClean client = MediaClean.builder().maxInstanceMemory(2048L << 20).build();
        int n = 0;
        for (String f : Arrays.copyOfRange(args, 1, args.length)) {
            String base = out.resolve(Integer.toString(n++)).toString();
            byte[] data = Files.readAllBytes(Path.of(f));
            try {
                Result r = client.clean(data, cliLimits);
                Files.write(Path.of(base + ".bin"), r.data());
                Files.writeString(Path.of(base + ".json"), json(r.report()), StandardCharsets.UTF_8);
                Files.writeString(Path.of(base + ".src"), f + "\n", StandardCharsets.UTF_8);
            } catch (MediaCleanException e) {
                Files.writeString(Path.of(base + ".err"), e.getClass().getSimpleName() + "\n", StandardCharsets.UTF_8);
                Files.writeString(Path.of(base + ".src"), f + "\n", StandardCharsets.UTF_8);
            }
        }
    }

    private static String json(Report rep) {
        StringBuilder sb = new StringBuilder("{\"Format\":").append(q(rep.format())).append(",\"Removed\":");
        list(sb, rep.removed());
        sb.append(",\"Kept\":");
        list(sb, rep.kept());
        return sb.append("}\n").toString();
    }

    private static void list(StringBuilder sb, java.util.List<Finding> fs) {
        sb.append('[');
        for (int i = 0; i < fs.size(); i++) {
            Finding f = fs.get(i);
            if (i > 0) {
                sb.append(',');
            }
            sb.append("{\"Kind\":").append(q(f.kind()))
              .append(",\"Location\":").append(q(f.location()))
              .append(",\"Count\":").append(f.count())
              .append(",\"Value\":").append(q(f.value())).append('}');
        }
        sb.append(']');
    }

    private static String q(String s) {
        StringBuilder sb = new StringBuilder("\"");
        for (char c : s.toCharArray()) {
            switch (c) {
                case '"' -> sb.append("\\\"");
                case '\\' -> sb.append("\\\\");
                case '\n' -> sb.append("\\n");
                case '\r' -> sb.append("\\r");
                case '\t' -> sb.append("\\t");
                default -> {
                    if (c < 0x20) {
                        sb.append(String.format("\\u%04x", (int) c));
                    } else {
                        sb.append(c);
                    }
                }
            }
        }
        return sb.append('"').toString();
    }
}
