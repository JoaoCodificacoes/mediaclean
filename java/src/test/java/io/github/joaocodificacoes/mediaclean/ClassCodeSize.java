package io.github.joaocodificacoes.mediaclean;

import java.io.IOException;
import java.io.InputStream;
import java.nio.ByteBuffer;
import java.util.Map;
import java.util.Optional;

/**
 * Reads the bytecode length of methods from a compiled class file. Only what the
 * size check needs: the constant pool names, the methods and their Code attribute.
 */
final class ClassCodeSize {

    private ClassCodeSize() {
    }

    /** Length in bytes of the Code attribute of {@code method} in the class at {@code resource}. */
    static Optional<Integer> codeLength(String resource, String method) throws IOException {
        Integer size = codeLengths(resource).get(method);
        return Optional.ofNullable(size);
    }

    /** Code attribute length of every method with code in the class at {@code resource}; empty if absent. */
    static java.util.Map<String, Integer> codeLengths(String resource) throws IOException {
        java.util.Map<String, Integer> out = new java.util.HashMap<>();
        try (InputStream in = ClassCodeSize.class.getClassLoader().getResourceAsStream(resource)) {
            if (in == null) {
                return out;
            }
            ByteBuffer b = ByteBuffer.wrap(in.readAllBytes());
            b.position(8);
            int count = Short.toUnsignedInt(b.getShort());
            String[] utf = new String[count];
            for (int i = 1; i < count; i++) {
                int tag = b.get() & 0xFF;
                switch (tag) {
                    case 1 -> {
                        int n = Short.toUnsignedInt(b.getShort());
                        byte[] s = new byte[n];
                        b.get(s);
                        utf[i] = new String(s, java.nio.charset.StandardCharsets.UTF_8);
                    }
                    case 3, 4 -> b.position(b.position() + 4);
                    case 5, 6 -> {
                        b.position(b.position() + 8);
                        i++;
                    }
                    case 7, 8, 16, 19, 20 -> b.position(b.position() + 2);
                    case 9, 10, 11, 12, 17, 18 -> b.position(b.position() + 4);
                    case 15 -> b.position(b.position() + 3);
                    default -> throw new IOException("unknown constant tag " + tag);
                }
            }
            b.position(b.position() + 6);
            int interfaces = Short.toUnsignedInt(b.getShort());
            b.position(b.position() + 2 * interfaces);
            skipMembers(b, utf);
            int methods = Short.toUnsignedInt(b.getShort());
            for (int m = 0; m < methods; m++) {
                b.position(b.position() + 2);
                String name = utf[Short.toUnsignedInt(b.getShort())];
                b.position(b.position() + 2);
                int codeLen = -1;
                int attrs = Short.toUnsignedInt(b.getShort());
                for (int a = 0; a < attrs; a++) {
                    String an = utf[Short.toUnsignedInt(b.getShort())];
                    int len = b.getInt();
                    int next = b.position() + len;
                    if (an.equals("Code")) {
                        b.position(b.position() + 4);
                        codeLen = b.getInt();
                    }
                    b.position(next);
                }
                if (codeLen >= 0) {
                    out.put(name, codeLen);
                }
            }
            return out;
        }
    }

    private static void skipMembers(ByteBuffer b, String[] utf) {
        // Fields are skipped by reading their attributes, so the method table can be reached.
        int fields = Short.toUnsignedInt(b.getShort());
        for (int f = 0; f < fields; f++) {
            b.position(b.position() + 6);
            int attrs = Short.toUnsignedInt(b.getShort());
            for (int a = 0; a < attrs; a++) {
                b.position(b.position() + 2);
                int len = b.getInt();
                b.position(b.position() + len);
            }
        }
    }
}
