package io.github.joaocodificacoes.mediaclean;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.stream.Stream;
import org.junit.jupiter.api.Test;

/**
 * Keeps the list of formats in the Go code only. A format added to clean/ must
 * need no change to this package, so no format name may appear in its sources.
 */
class FormatListTest {

    private static final Pattern FORMAT_CONST = Pattern.compile("Format\\w+\\s+Format\\s*=\\s*\"(\\w+)\"");

    @Test
    void noFormatNameIsHardCodedInTheJavaSources() throws IOException {
        List<String> names = goFormatNames();
        assertTrue(names.size() >= 20, "expected the Go format list, found " + names);
        List<String> offenders = new ArrayList<>();
        try (Stream<Path> files = Files.walk(Path.of("src", "main", "java"))) {
            for (Path p : files.filter(Files::isRegularFile).toList()) {
                String src = Files.readString(p, StandardCharsets.UTF_8);
                for (String name : names) {
                    if (src.contains("\"" + name + "\"")) {
                        offenders.add(p + " contains \"" + name + "\"");
                    }
                }
            }
        }
        assertTrue(offenders.isEmpty(), "format names must come from the service: " + offenders);
    }

    @Test
    void goFormatListIsTheSingleSource() throws IOException {
        // The check above reads clean/clean.go. If that file moves, this fails, so the test is not silently empty.
        assertFalse(goFormatNames().isEmpty());
    }

    private static List<String> goFormatNames() throws IOException {
        Path go = Path.of("..", "clean", "clean.go");
        String src = Files.readString(go, StandardCharsets.UTF_8);
        List<String> names = new ArrayList<>();
        Matcher m = FORMAT_CONST.matcher(src);
        while (m.find()) {
            names.add(m.group(1));
        }
        return names;
    }
}
