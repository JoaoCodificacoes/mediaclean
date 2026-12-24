package io.github.joaocodificacoes.mediaclean;

import java.util.List;

/**
 * The file formats the cleaner recognises, in the order the Go code lists them
 * (clean/clean.go). A file in any other format is refused as unsupported.
 *
 * <p>The names are the {@link Report#format()} values. A test in this package
 * checks that this list matches the Go constants exactly, so a format added on the
 * Go side fails the Java build until it is listed here.
 */
public final class Formats {

    /** Every format name, in Go's order. */
    public static final List<String> NAMES = List.of(
            "JPEG", "PNG", "GIF", "WEBP", "BMP", "PNM", "SVG", "SVGZ", "MP4", "MOV", "M4A", "M4V",
            "M4B", "3GP", "F4V", "MP3", "AAC", "WAV", "AVI", "ASF", "AIFF", "FLAC", "ZIP", "ODF",
            "EPUB", "GZIP", "TAR.GZ", "DOCX", "DOCM", "DOTX", "XLSX", "XLSM", "XLTX", "PPTX",
            "PPTM", "PPSX", "POTX", "TORRENT", "TAR", "XML", "CSS", "JP2", "J2K", "JPEG XL", "PDF",
            "MKV", "MKA", "WEBM", "OGG", "TIFF", "PSD", "HEIC", "AVIF", "CR3");

    private Formats() {
    }
}
