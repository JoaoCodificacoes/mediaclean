package io.github.joaocodificacoes.mediaclean;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.junit.jupiter.api.Test;

/**
 * Keeps {@link Formats#NAMES} equal to the Go format constants in clean/clean.go:
 * the same names in the same order, none missing and none extra. A format added
 * on the Go side fails this test until it is added to {@link Formats}.
 */
class FormatListTest {

    private static final Pattern FORMAT_CONST = Pattern.compile("Format\\w+\\s+Format\\s*=\\s*\"([^\"]+)\"");

    @Test
    void javaListIsTheGoFormatList() throws IOException {
        List<String> goNames = goFormatNames();
        assertTrue(goNames.size() >= 20, "expected the Go format list, found " + goNames);
        assertEquals(goNames, Formats.NAMES, "Formats.NAMES must match clean/clean.go in order");
    }

    @Test
    void javaListHasNoDuplicates() {
        assertEquals(Formats.NAMES.size(), new HashSet<>(Formats.NAMES).size());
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
