package io.github.joaocodificacoes.mediaclean.bench;

import io.github.joaocodificacoes.mediaclean.MediaClean;
import io.github.joaocodificacoes.mediaclean.Options;
import java.awt.image.BufferedImage;
import java.io.ByteArrayOutputStream;
import java.lang.management.ManagementFactory;
import java.lang.management.ThreadMXBean;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.function.Function;
import javax.imageio.ImageIO;
import org.apache.commons.imaging.Imaging;
import org.apache.commons.imaging.formats.jpeg.exif.ExifRewriter;
import org.apache.commons.imaging.formats.jpeg.iptc.JpegIptcRewriter;
import org.apache.commons.imaging.formats.jpeg.xmp.JpegXmpRewriter;

/**
 * Benchmark, test scope only: CPU time of MediaClean and of an Apache Commons
 * Imaging (1.0.0-alpha6) metadata removal on the same file, and which planted
 * metadata markers each one leaves in its output.
 *
 * <p>One run measures one tool on one file in a fresh JVM, so the first call is a
 * real first call. Output is one tab-separated line, which scripts/bench-commons.sh
 * collects into the results table.
 *
 * <p>Commons has no PNG or GIF metadata writer in this version, so for those formats
 * its removal is decode (Imaging.getBufferedImage) followed by an ImageIO re-encode.
 * For JPEG it is the chain Exif, then XMP, then IPTC removal.
 *
 * <p>Usage: CommonsComparison (mediaclean|commons) FILE REPS
 */
public final class CommonsComparison {

    /** Strings planted by scripts/make-bench-inputs.py. Each is searched for in the output. */
    static final List<String> MARKERS = List.of("PLANT-EXIF", "PLANT-XMP", "PLANT-IPTC", "PLANT-COM", "PLANT-TEXT");

    private CommonsComparison() {
    }

    public static void main(String[] args) throws Exception {
        String tool = args[0];
        Path file = Path.of(args[1]);
        int reps = Integer.parseInt(args[2]);
        byte[] in = Files.readAllBytes(file);
        String ext = name(file).endsWith(".jpg") ? "jpg" : name(file).endsWith(".png") ? "png" : "gif";
        ThreadMXBean tm = ManagementFactory.getThreadMXBean();

        MediaClean mc = tool.equals("mediaclean")
                ? MediaClean.builder().maxInstanceMemory(1024L << 20).build()
                : null;
        Options opts = Options.builder().maxInputBytes(Options.MAX_INPUT_BYTES_LIMIT).build();
        Function<byte[], byte[]> clean = tool.equals("mediaclean")
                ? b -> mc.clean(b, opts).data()
                : b -> {
                    try {
                        return commons(b, ext);
                    } catch (Exception e) {
                        throw new IllegalStateException(e);
                    }
                };

        long t0 = tm.getCurrentThreadCpuTime();
        byte[] out = clean.apply(in);
        double first = (tm.getCurrentThreadCpuTime() - t0) / 1e6;

        List<Double> warm = new ArrayList<>();
        for (int i = 0; i < reps; i++) {
            long s = tm.getCurrentThreadCpuTime();
            out = clean.apply(in);
            warm.add((tm.getCurrentThreadCpuTime() - s) / 1e6);
        }
        Collections.sort(warm);
        double median = warm.isEmpty() ? first : warm.get(warm.size() / 2);
        double min = warm.isEmpty() ? first : warm.get(0);

        StringBuilder left = new StringBuilder();
        String text = new String(out, StandardCharsets.ISO_8859_1);
        for (String m : MARKERS) {
            if (text.contains(m)) {
                left.append(left.length() == 0 ? "" : ",").append(m);
            }
        }
        System.out.printf("%s\t%s\t%.1f\t%.1f\t%.1f\t%d\t%s%n", tool, name(file), first, median, min, out.length,
                left.length() == 0 ? "none" : left);
        if (mc != null) {
            mc.close();
        }
    }

    static byte[] commons(byte[] in, String ext) throws Exception {
        if (ext.equals("jpg")) {
            ByteArrayOutputStream a = new ByteArrayOutputStream();
            new ExifRewriter().removeExifMetadata(in, a);
            ByteArrayOutputStream b = new ByteArrayOutputStream();
            new JpegXmpRewriter().removeXmpXml(a.toByteArray(), b);
            ByteArrayOutputStream c = new ByteArrayOutputStream();
            new JpegIptcRewriter().removeIptc(b.toByteArray(), c);
            return c.toByteArray();
        }
        BufferedImage img = Imaging.getBufferedImage(in);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        ImageIO.write(img, ext.equals("gif") ? "gif" : "png", out);
        return out.toByteArray();
    }

    private static String name(Path p) {
        return p.getFileName().toString();
    }
}
