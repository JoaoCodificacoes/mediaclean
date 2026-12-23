#!/usr/bin/env python3
"""Applies one mutation at a time to a scratch copy of the clean package and runs its tests.

A mutation is CAUGHT when at least one test fails, SURVIVED when every test passes.
Run from anywhere: python3 -I scripts/gates/mutate.py
"""
import os, re, shutil, subprocess, sys, tempfile

SRC = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
MUTATIONS = [
    ("jpeg XMP removal reported but not done", "clean/jpeg.go",
     'j.remove(KindXMP, "APP1 XMP packet", 1)', 'j.keep(KindXMP, "APP1 XMP packet", 1)'),
    ("PNG text chunk kept", "clean/png.go",
     '\t\t\tremovePNGText(j, typ, body)', '\t\t\tout = appendPNGChunk(out, typ, body)'),
    ("ISO undescribed-media bound removed", "clean/iso.go",
     'const maxMediaGap = 64', 'const maxMediaGap = 1 << 40'),
    ("planPayload containment check removed", "clean/iso_layout.go",
     'if !insideOne(mdats, c) {', 'if false && !insideOne(mdats, c) {'),
    ("ICC device manufacturer tag kept", "clean/icc.go",
     '"dmnd": "device manufacturer description",', ''),
    ("AIFC compression not checked", "clean/aiff.go",
     '!aifcKnownCompression[comp] {', 'false && !aifcKnownCompression[comp] {'),
    ("sample entry vendor not cleared", "clean/iso_build.go",
     'clearVendor(j, entry[8+12:8+16], "sample entry vendor code")', '_ = entry'),
    ("WAV LIST INFO kept", "clean/wav.go",
     '\t\t\twavList(j, c.body)', '\t\t\tbody = appendRIFFChunk(body, c.typ, c.body)'),
    ("MP4 sample bytes altered", "clean/iso.go",
     '*out = append(*out, src...)', '*out = append(*out, src...)\n\t\t\tif len(*out) > 0 {\n\t\t\t\t(*out)[len(*out)-1] ^= 1\n\t\t\t}'),
    ("MP4 creation times not zeroed", "clean/iso_build.go",
     '\t\tout[i] = 0\n', '\t\tout[i] = out[i]\n'),
    ("planPayload offset off by one", "clean/iso_layout.go",
     'rel[i][k] = total\n', 'rel[i][k] = total + 1\n'),
    ("ICC header not scrubbed", "clean/icc.go",
     '\tzeroHeader(j, out)\n', '\t_ = out\n'),
    ("AMR vendor not cleared", "clean/iso_build.go",
     'clearAMRVendor(j, entry)', '_ = entry'),
    ("SVG white space written outside root", "clean/svg.go",
     '\t\t\treturn nil\n\t\t}\n\t\tif w.skip == 0 {',
     '\t\t}\n\t\tif w.skip == 0 {'),
    ("SVG title and description kept", "clean/svg.go",
     'case isSVGName(t.Name, "title") || isSVGName(t.Name, "desc"):', 'case false:'),
    ("chapter reference to picture or sound track not refused", "clean/iso.go",
     'if chapters[t.id] && (t.handler == "vide"', 'if false && chapters[t.id] && (t.handler == "vide"'),
    ("MP4 subtitle track dropped", "clean/iso_track.go",
     'case subtitleHandlers[t.handler]:', 'case false && subtitleHandlers[t.handler]:'),
    ("MP4 tref to removed track kept", "clean/iso_build.go",
     'if keptIDs[be32(p, i)] {', 'if true || keptIDs[be32(p, i)] {'),
    ("SVG attribute allow-list not applied", "clean/svg.go",
     'case !svgAttributeAllowed[local]:', 'case false && !svgAttributeAllowed[local]:'),
    ("SVG external href kept", "clean/svg.go",
     '\tw.j.remove(KindProvenance, "SVG "+what+" to an external file or URL", 1)\n\treturn "", false, nil',
     '\treturn v, true, nil'),
    ("SVG malformed style element passed raw", "clean/svg.go",
     '\t\tw.j.remove(KindUnknownBlock, "SVG style element is malformed CSS (dropped)", 1)\n\t\treturn',
     '\t\tw.j.remove(KindUnknownBlock, "SVG style element is malformed CSS (dropped)", 1)\n\t\txml.EscapeText(&w.out, css)\n\t\treturn'),
    ("SVG CSS property with external url kept", "clean/svg_css.go",
     '\tif !cssValueLocal(value) {\n\t\treturn "", &cssDrop{KindProvenance, "CSS property "',
     '\tif false && !cssValueLocal(value) {\n\t\treturn "", &cssDrop{KindProvenance, "CSS property "'),
    ("SVG embedded PNG not cleaned", "clean/svg.go",
     'res, err := Clean(w.j.ctx, raw, w.j.opts)', 'res, err := Result{Data: raw, Format: svgRasterMIME[mime]}, error(nil)'),
    ("SVG uncleanable embedded image kept", "clean/svg.go",
     'return "", fmt.Errorf("%w: embedded image cannot be cleaned: %v", ErrUnsupported, err)',
     'return v, nil; _ = err'),
    ("QuickTime v1/v2 compressed audio refused", "clean/iso_track.go",
     '(v == 1 || v == 2) && pcmSampleEntries[typ]', '(v == 1 || v == 2)'),
    ("QuickTime v1 PCM not refused", "clean/iso_track.go",
     '(v == 1 || v == 2) && pcmSampleEntries[typ]', '(v == 1 || v == 2) && false'),
    ("QuickTime wave children not filtered", "clean/iso_sound.go",
     'if soundWaveKeep[k.typ] {', 'if true || soundWaveKeep[k.typ] {'),
    ("fragment data offsets not rewritten", "clean/iso_frag.go",
     'binary.BigEndian.PutUint32(p.bytes[fp.at:], uint32(int32(value)))', '_ = value'),
    ("traf child not on the allow-list kept", "clean/iso_frag.go",
     'j.remove(KindUnknownBlock, "traf child "+k.typ, 1)', 'out = append(out, data[k.start:k.end]...)'),
    ("fragment absolute base not rewritten", "clean/iso_frag.go",
     'v, err := mapOld(fp.base)', 'v, err := fp.base, error(nil)'),
    ("unknown top-level box in fragments not reported", "clean/iso_frag.go",
     'default:\n\t\t\tj.remove(KindUnknownBlock, "top-level "+b.typ+" box", 1)\n\t\t}\n\t}\n\treturn pieces, nil',
     'default:\n\t\t}\n\t}\n\treturn pieces, nil'),
    ("visual compressor name not cleared", "clean/iso_build.go",
     '\tfor i := range name {\n\t\tname[i] = 0\n\t}', ''),
    ("H.264/H.265 SEI user data not neutralised", "clean/iso_sei.go",
     '\tif n.removed == 0 || n.kept > 0 {\n\t\treturn n, nil\n\t}', '\tif true {\n\t\treturn n, nil\n\t}'),
    ("caption SEI (ATSC T.35) removed", "clean/iso_sei.go",
     'if provider == 0x0031 || provider == 0x003C {', 'if false && (provider == 0x0031 || provider == 0x003C) {'),
    ("SEI inside hvcC parameter array not neutralised", "clean/iso_sei.go",
     '\t\tif nalIsSEI(c, nal) {\n\t\t\tif err := reportSEI(j, c, nal)', '\t\tif false && nalIsSEI(c, nal) {\n\t\t\tif err := reportSEI(j, c, nal)'),
    ("AAC track not listed as kept encoder text", "clean/iso.go",
     'if t.entry == "mp4a" {', 'if false && t.entry == "mp4a" {'),
    ("encoder name in MP3 frame not listed", "clean/mp3.go",
     'if mp3HasEncoderName(data[pos : pos+n]) {', 'if false && mp3HasEncoderName(data[pos : pos+n]) {'),
    ("fragment samples not neutralised", "clean/iso_frag.go",
     'if t == nil || t.codec == codecNone {', 'if true || t == nil || t.codec == codecNone {'),
    ("fragmented AAC track not listed as kept", "clean/iso.go",
     '\t\tkeepTrackNotes(j, t)\n\t}\n\tftyp := []byte(nil)', '\t}\n\tftyp := []byte(nil)'),
    ("FLAC removed tag text not reported", "clean/flac.go",
     'j.removeValue(KindTags, "FLAC Vorbis comment tag", string(body[p:p+n]))', '_ = string(body[p : p+n])'),
    ("FLAC bytes after the last frame kept", "clean/flac.go",
     'out = append(out, data[first:end]...)', 'out = append(out, data[first:]...)'),
    ("FLAC frame footer CRC-16 not checked", "clean/flac_frame.go",
     'if flacCRC16(data[pos:end]) != uint16(data[end])<<8|uint16(data[end+1]) {',
     'if false && flacCRC16(data[pos:end]) != uint16(data[end])<<8|uint16(data[end+1]) {'),
    ("FLAC valid frames after a gap not refused", "clean/flac_frame.go",
     'if next >= 0 {', 'if false && next >= 0 {'),
    ("FLAC 32-bit sample size code refused", "clean/flac_frame.go",
     '\t\tbps = 32 // libFLAC', '\t\treturn 0, 0, false // libFLAC'),
    ("SVG unread custom property kept", "clean/svg_css.go",
     'if !env.varKept(strings.TrimSpace(cssDecode(name))) {', 'if false && !env.varKept(strings.TrimSpace(cssDecode(name))) {'),
    ("SVG custom property chain not settled", "clean/svg.go",
     'if !allVars && sameNames(next, names) {', 'if !allVars {'),
    ("SVG selector on a removed attribute kept", "clean/svg_css_env.go",
     'if !selectorAttributeKept(strings.TrimSpace(name)) {', 'if false && !selectorAttributeKept(strings.TrimSpace(name)) {'),
    ("SVG selector on an unknown element kept", "clean/svg_css_env.go",
     'if atStart && !svgElementNames[d[start:i]] {', 'if false && atStart && !svgElementNames[d[start:i]] {'),
    ("SVG CSS font-family not reported", "clean/svg_css.go",
     'env.keep("CSS font-family names kept (free text)")', '_ = env'),
    ("ZIP member not cleaned recursively", "clean/zip.go",
     'cleaned, sub, err := cleanEmbedded(j, plain)', 'cleaned, sub, err := plain, j, error(nil)'),
    ("ZIP archive comment not reported", "clean/zip.go",
     'if len(arc.comment) > 0 {', 'if false && len(arc.comment) > 0 {'),
    ("ZIP stored member CRC not checked", "clean/zip.go",
     'if uint32(len(m.data)) != m.usize || crc32.ChecksumIEEE(m.data) != m.crc {',
     'if false && uint32(len(m.data)) != m.usize {'),
    ("ZIP duplicate member names allowed", "clean/zip.go",
     'if seen[m.name] {', 'if false && seen[m.name] {'),
    ("ZIP path traversal name allowed", "clean/zip.go",
     'if part == ".." {', 'if false && part == ".." {'),
    ("ZIP Office package cleaned as a plain archive", "clean/zip.go",
     'case name == "[content_types].xml":', 'case name == "[content_types].xmlx":'),
    ("ZIP encrypted member not refused", "clean/zip.go",
     'if m.flags&1 != 0 {', 'if false && m.flags&1 != 0 {'),
    ("SVG style attributes dropped", "clean/svg.go",
     '\tcase lower == "style":', '\tcase lower == "style" && false:'),
    ("SVG style element text written unfiltered", "clean/svg.go",
     'xml.EscapeText(&w.out, []byte(sheet))', 'xml.EscapeText(&w.out, css)'),
    ("SVG class names not reported", "clean/svg.go",
     '\t\tw.j.keep(KindStructure, "class attribute (names are kept as written, not renamed, see Known limits)", 1)',
     '\t\t_ = 0'),
    ("CSS value ending in an escape not dropped", "clean/svg_css.go",
     '\tif oddTrailingBackslash(value) {', '\tif false && oddTrailingBackslash(value) {'),
    ("JPEG ICC profile dropped silently", "clean/jpeg.go",
     'j.keep(KindColorProfile, "APP2 ICC profile (identifying fields scrubbed)", 1)',
     'j.keep(KindColorProfile, "APP2 ICC profile (identifying fields scrubbed)", 1)\n\t\tif len(body) > 0 {\n\t\t\treturn out\n\t\t}'),
    ("PDF allow-list accepts every key", "clean/pdf_schema.go",
     '\tif r, ok := keys["*"]; ok {\n\t\treturn r, true\n\t}\n\treturn "", false',
     '\tif r, ok := keys["*"]; ok {\n\t\treturn r, true\n\t}\n\treturn "x", true'),
    ("PDF map value type not checked", "clean/pdf_schema.go",
     '\t"fontmap":       {"*": "d"},', '\t"fontmap":       {"*": "x"},'),
    ("PDF earlier revision overrides newer object", "clean/pdf_xref.go",
     '\t\tif _, done := f.entries[num]; !done {\n\t\t\tf.entries[num] = e', '\t\tif true {\n\t\t\tf.entries[num] = e'),
    ("PDF content property list count dropped", "clean/pdf_content.go",
     '\t\tst.propLists++\n', ''),
    ("PDF JavaScript key kept in actions", "clean/pdf_schema.go",
     '"Next": "xa", "State": "a",', '"Next": "xa", "JS": "x", "State": "a",'),
    ("PDF local URI kept", "clean/pdf_clean.go",
     'ok && isLocalURI(str) {', 'ok && isLocalURI(str) && false {'),
    ("PDF decompression budget not charged", "clean/pdf_filters.go",
     'if err := j.addDecompressed(int64(len(out))); err != nil {', 'if err := error(nil); err != nil {'),
    ("PDF content comments not removed", "clean/pdf_content.go",
     '\t\t\t*comments++\n', ''),
    ("PDF JPEG keeps EXIF orientation", "clean/jpeg.go",
     '\t\tif j.pdfImage {', '\t\tif false && j.pdfImage {'),
    ("PDF image filter rewritten as Flate", "clean/pdf_clean.go",
     '\tif reencoded && subtype != "Image" {', '\tif reencoded {'),
    ("PDF ColorTransform dropped", "clean/pdf_clean.go",
     '\t\tif k == "ColorTransform" {', '\t\tif k == "ColorTransformX" {'),
    ("PDF inline JPEG not refused", "clean/pdf_content.go",
     '\t\t\t\tif string(t2) == "/DCT" || string(t2) == "/DCTDecode" {', '\t\t\t\tif false {'),
    ("PDF unparseable ICC fallback disabled", "clean/pdf_clean.go",
     '\t\tif dev, ok := c.iccFallback(t); ok {', '\t\tif dev, ok := c.iccFallback(t); ok && false {'),
    ("Matroska Info title kept", "clean/matroska_schema.go",
     'mkvDropped("Title", KindTags)', 'mkvPlain("Title")'),
    ("Matroska Tags kept", "clean/matroska.go",
     'j.remove(KindTags, "Matroska Tags", 1)', 'st.emit(mkvTags, c.body, nil)'),
    ("Matroska video SEI not neutralised", "clean/matroska.go",
     'if err := neutraliseSamples(st.j, frame, []uint64{uint64(len(frame))}, c, lengthSize); err != nil {',
     '_ = frame\n\t_ = lengthSize\n\tif err := error(nil); err != nil {'),
    ("Matroska cue cluster positions not rewritten", "clean/matroska.go",
     'v, ok = st.newClusters[p.old]', 'v, ok = p.old, true'),
    ("Matroska SeekHead positions not patched", "clean/matroska.go",
     'v, ok = st.positions[p.target]', 'v, ok = 0, true'),
    ("Matroska Vorbis comment packet kept", "clean/matroska_codec.go",
     'out = append(out, newComment...)', 'out = append(out, comment...)'),
    ("Matroska ASS script title kept", "clean/matroska_codec.go",
     'if assMetadataKeys[key] {', 'if false && assMetadataKeys[key] {'),
    ("Matroska FLAC picture block kept", "clean/matroska_codec.go",
     'if typ == 0 {', 'if true {'),
    ("Matroska font kept without subtitles", "clean/matroska.go",
     'if !st.hasASS || !isFontMIME(mime) {', 'if !isFontMIME(mime) {'),
    ("Matroska damaged element ends the list silently", "clean/matroska.go",
     'e, err := ebmlNext(b, off)\n\t\t\tif err != nil {\n\t\t\t\treturn nil, err',
     'e, err := ebmlNext(b, off)\n\t\t\tif err != nil {\n\t\t\t\treturn out, nil'),
    ("Ogg comment packet kept", "clean/ogg.go",
     'oggReplacePacket(&pages[p.page], p.seg0, p.seg1, oggEmptyComments(prefix, framed))',
     'oggReplacePacket(&pages[p.page], p.seg0, p.seg1, p.data)'),
    ("Ogg serial number kept", "clean/ogg.go",
     'out = oggEncodePage(out, pg, serials[pg.serial])', 'out = oggEncodePage(out, pg, pg.serial)'),
    ("Ogg comment spanning two pages accepted", "clean/ogg.go",
     'if p.page != p.endPage {', 'if false && p.page != p.endPage {'),
    ("Ogg unrecognised codec accepted", "clean/ogg.go",
     'if codec == "" {', 'if false && codec == "" {'),
    ("Ogg granule position zeroed", "clean/ogg.go",
     'binary.LittleEndian.AppendUint64(out, pg.granule)', 'binary.LittleEndian.AppendUint64(out, 0)'),
    ("Ogg page checksum not recomputed", "clean/ogg.go",
     'binary.LittleEndian.PutUint32(out[start+22:], oggCRC(out[start:]))',
     'binary.LittleEndian.PutUint32(out[start+22:], 0)'),
]

def go_test(dst):
    r = subprocess.run(["go", "test", "-count=1", "./clean"], cwd=dst,
                       stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=900)
    out = r.stdout.decode("utf-8", "replace")
    failed = sorted(set(re.findall(r"--- FAIL: (\S+)", out)))
    build_err = "[build failed]" in out or re.search(r"^# ", out, re.M) and r.returncode != 0 and not failed
    return r.returncode, failed, out

def main():
    base = tempfile.mkdtemp(prefix="mut-")
    results = []
    try:
        only = os.environ.get("MUTATE_ONLY", "")
        for name, rel, old, new in MUTATIONS:
            if only and only not in name:
                continue
            dst = os.path.join(base, "repo")
            if os.path.exists(dst):
                shutil.rmtree(dst)
            shutil.copytree(SRC, dst, ignore=shutil.ignore_patterns(".git", "*.tsv", "docs", "web", "scripts", "fixtures"))
            path = os.path.join(dst, rel)
            with open(path) as f:
                src = f.read()
            n = src.count(old)
            if n != 1:
                results.append((name, "NOT APPLIED (%d matches)" % n, []))
                continue
            with open(path, "w") as f:
                f.write(src.replace(old, new))
            code, failed, out = go_test(dst)
            if code != 0 and not failed:
                results.append((name, "BUILD BROKEN", []))
            elif failed:
                results.append((name, "CAUGHT", failed))
            else:
                results.append((name, "SURVIVED", []))
    finally:
        shutil.rmtree(base, ignore_errors=True)
    for name, verdict, failed in results:
        print("%-12s %-46s %s" % (verdict, name, ", ".join(failed)))
    # Only CAUGHT is a pass: a survivor, a stale pattern or a broken build fails the run.
    return 0 if all(v == "CAUGHT" for _, v, _ in results) else 1

if __name__ == "__main__":
    sys.exit(main())
