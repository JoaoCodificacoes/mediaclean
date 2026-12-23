package io.github.joaocodificacoes.mediaclean;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

import java.util.List;
import org.junit.jupiter.api.Test;

class WireTest {

    @Test
    void decodesOkRecord() {
        byte[] data = {1, 2, 3};
        Wire.Decoded d = Wire.decodeFull(Records.okRecord("JPEG", data));
        assertEquals(Wire.OK, d.status());
        assertEquals("JPEG", d.format());
        assertArrayEquals(data, d.data());
        assertEquals(List.of(new Finding("gps", "Exif/GPS", 3, "")), d.removed());
        assertEquals(List.of(new Finding("color_profile", "ICC", 1, "")), d.kept());
    }

    @Test
    void unknownFormatNameIsPassedThrough() {
        Wire.Decoded d = Wire.decodeFull(Records.okRecord("A_FORMAT_ADDED_LATER", new byte[0]));
        assertEquals("A_FORMAT_ADDED_LATER", d.format());
    }

    @Test
    void errorStatusesCarryTheirMessage() {
        for (int status = 1; status <= 6; status++) {
            Wire.Decoded d = Wire.decodeFull(Records.errorRecord(status, "clean: something"));
            assertEquals(status, d.status());
            assertEquals("clean: something", d.message());
        }
    }

    @Test
    void rejectsTruncatedRecord() {
        byte[] rec = Records.okRecord("PNG", new byte[10]);
        byte[] cut = java.util.Arrays.copyOf(rec, rec.length - 3);
        assertThrows(MediaCleanException.class, () -> Wire.decodeFull(cut));
    }

    @Test
    void rejectsLengthThatDoesNotMatch() {
        byte[] rec = Records.okRecord("PNG", new byte[10]);
        rec[0]++;
        assertThrows(MediaCleanException.class, () -> Wire.decodeFull(rec));
    }

    @Test
    void rejectsHugeInnerLengthWithoutAllocating() {
        // status ok, format length 0xFFFFFFFF
        byte[] rec = Records.start().u32(0).u32(0xFFFFFFFFL).build();
        assertThrows(MediaCleanException.class, () -> Wire.decodeFull(rec));
    }

    @Test
    void rejectsFindingCountLargerThanTheRecord() {
        byte[] rec = Records.start().u32(0).str("PNG").bytes(new byte[0]).u32(1_000_000).build();
        assertThrows(MediaCleanException.class, () -> Wire.decodeFull(rec));
    }

    @Test
    void rejectsExtraBytes() {
        byte[] good = Records.okRecord("PNG", new byte[0]);
        byte[] padded = java.util.Arrays.copyOf(good, good.length + 1);
        java.nio.ByteBuffer.wrap(padded).order(java.nio.ByteOrder.LITTLE_ENDIAN).putInt(0, good.length + 1);
        assertThrows(MediaCleanException.class, () -> Wire.decodeFull(padded));
    }
}
