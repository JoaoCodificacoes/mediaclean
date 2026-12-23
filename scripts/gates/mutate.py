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
    ("ZIP member not cleaned recursively", "clean/member.go",
     'out, sub, err := cleanEmbedded(j, plain)', 'out, sub, err := plain, j, error(nil)'),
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
    ("gzip original name not reported", "clean/gzip.go",
     'j.remove(KindProvenance, "gzip original file name", 1)', '_ = h.Name'),
    ("gzip bytes after the members not reported", "clean/gzip.go",
     'j.remove(KindTrailing, "bytes after the gzip members", len(rest))', '_ = len(rest)'),
    ("gzip second member not read", "clean/gzip.go",
     'if len(rest) < 2 || rest[0] != 0x1F || rest[1] != 0x8B {', 'if true || len(rest) < 2 || rest[0] != 0x1F || rest[1] != 0x8B {'),
    ("gzip unknown content passed through", "clean/gzip.go",
     'return nil, fmt.Errorf("%w: gzip content is not a known format", ErrUnsupported)', 'return gzipWrite(inner)'),
    ("gzip inner content not cleaned", "clean/gzip.go",
     'cleaned, sub, err := cleanEmbedded(j, inner)', 'cleaned, sub, err := inner, j, error(nil)'),
    ("XML metadata element kept", "clean/xml.go",
     'if kind, meta := metadataVocab[t.Name.Space]; meta {', 'if kind, meta := metadataVocab[t.Name.Space]; meta && false {'),
    ("XML metadata attribute kept", "clean/xml.go",
     'if kind, meta := metadataVocab[a.Name.Space]; meta {', 'if kind, meta := metadataVocab[a.Name.Space]; meta && false {'),
    ("XML comment written", "clean/xml.go",
     'w.j.remove(KindComment, "XML comment", 1)', 'w.j.remove(KindComment, "XML comment", 1)\n\t\t\tw.out.WriteString("<!--" + string(t) + "-->")'),
    ("XML external stylesheet kept", "clean/xml.go",
     'if relativeTarget(href) {', 'if relativeTarget(href) || len(href) >= 0 {'),
    ("XML entity DTD accepted", "clean/xml.go",
     'if strings.Contains(upper, "ENTITY") || strings.Contains(upper, "ATTLIST") || strings.Contains(s, "[") {',
     'if false && (strings.Contains(upper, "ENTITY") || strings.Contains(upper, "ATTLIST") || strings.Contains(s, "[")) {'),
    ("XML metadata-only root not refused", "clean/xml.go",
     'if w.rootGone {', 'if false && w.rootGone {'),
    ("CSS external declaration kept", "clean/svg_css.go",
     'if !cssValueLocal(value) {\n\t\treturn "", &cssDrop{KindProvenance, "CSS property "', 'if false && !cssValueLocal(value) {\n\t\treturn "", &cssDrop{KindProvenance, "CSS property "'),
    ("CSS empty output not refused", "clean/css.go",
     'if !strings.Contains(out, "{") {', 'if false && !strings.Contains(out, "{") {'),
    ("XPS part names not refused", "clean/zip.go",
     'if strings.HasSuffix(name, ".fdseq") || strings.HasSuffix(name, ".fdoc") || strings.HasSuffix(name, ".fpage") {',
     'if false && (strings.HasSuffix(name, ".fdseq") || strings.HasSuffix(name, ".fdoc") || strings.HasSuffix(name, ".fpage")) {'),
    ("OPC content types not refused", "clean/zip.go",
     'case name == "[content_types].xml":', 'case name == "[content_types].xml" && false:'),
    ("TAR mtime written", "clean/tar_write.go",
     'putTAROctal(h[136:148], 0, 11)', 'putTAROctal(h[136:148], 1, 11)'),
    ("TAR device number kept", "clean/tar_write.go",
     'putTAROctal(h[329:337], 0, 7)', 'putTAROctal(h[329:337], 1, 7)'),
    ("TAR bytes after end not reported", "clean/tar_read.go",
     'j.remove(KindTrailing, "bytes after the TAR end-of-archive blocks", len(extra))', '_ = len(extra)'),
    ("TAR header checksum not checked", "clean/tar_read.go",
     'if want != unsigned && want != signed {', 'if false && want != unsigned && want != signed {'),
    ("TAR parent traversal allowed", "clean/tar_read.go",
     'if string(part) == ".." {', 'if false && string(part) == ".." {'),
    ("TAR absolute name allowed", "clean/tar_read.go",
     "if name[0] == '/' || (len(name) >= 2 && name[1] == ':')", "if (len(name) >= 2 && name[1] == ':')"),
    ("TAR escaping symbolic link allowed", "clean/tar.go",
     'if escapesArchive(path.Join(path.Dir(key), e.linkname)) {', 'if false && escapesArchive(path.Join(path.Dir(key), e.linkname)) {'),
    ("TAR disagreeing duplicates allowed", "clean/tar.go",
     'if prev.typ != e.typ || !bytes.Equal(prev.data, e.data) {', 'if false && (prev.typ != e.typ || !bytes.Equal(prev.data, e.data)) {'),
    ("TAR member through a symbolic link allowed", "clean/tar.go",
     'if symlinks[dir] {', 'if false && symlinks[dir] {'),
    ("TAR regular member not cleaned", "clean/tar.go",
     'out, cleaned, err := cleanMember(j, "TAR member", e.name, e.data)', 'out, cleaned, err := e.data, false, error(nil)'),
    ("TAR sparse map not checked against its size", "clean/tar_read.go",
     'if s.offset < prevEnd || s.numbytes < 0 || s.offset > h.realsize || s.numbytes > h.realsize-s.offset {',
     'if s.offset < prevEnd && false || s.numbytes < 0 || s.offset > h.realsize || s.numbytes > h.realsize-s.offset {'),
    ("torrent info re-encoded, not copied", "clean/torrent.go",
     'j.keep(KindStructure, "info dictionary (kept byte for byte: the info-hash depends on it)", 1)\n\t\t\tval = e.val.raw',
     'j.keep(KindStructure, "info dictionary (kept byte for byte: the info-hash depends on it)", 1)\n\t\t\tval = bencodeString(e.val.raw)'),
    ("torrent creation date kept", "clean/torrent.go",
     'j.remove(KindDates, "creation date", 1)\n\t\t\tcontinue',
     'j.keep(KindDates, "creation date", 1)\n\t\t\tval = e.val.raw'),
    ("torrent comment kept", "clean/torrent.go",
     'j.remove(KindComment, "torrent comment", 1)\n\t\t\tcontinue',
     'j.keep(KindComment, "torrent comment", 1)\n\t\t\tval = e.val.raw'),
    ("torrent trailing bytes not reported", "clean/torrent.go",
     'j.remove(KindTrailing, "bytes after the torrent dictionary", trailing)', '_ = trailing'),
    ("torrent passkey parameter not removed", "clean/torrent.go",
     'if sensitiveURLParams[string(bytes.ToLower(name))] {', 'if false && sensitiveURLParams[string(bytes.ToLower(name))] {'),
    ("torrent URL login not removed", "clean/torrent.go",
     'auth = auth[i+1:]', '_ = i'),
    ("torrent dictionary key order not checked", "clean/torrent_bencode.go",
     'if prev != nil && bytes.Compare(key, prev) <= 0 {', 'if false && prev != nil && bytes.Compare(key, prev) <= 0 {'),
    ("torrent integer leading zero accepted", "clean/torrent_bencode.go",
     "if len(digits) > 1 && digits[0] == '0' {", "if false && len(digits) > 1 && digits[0] == '0' {"),
    ("torrent encoding key always dropped", "clean/torrent.go",
     'if namesUTF8 {', 'if true || namesUTF8 {'),
    ("torrent detection accepts any d-text", "clean/torrent.go",
     "if len(data) < 2 || data[0] != 'd' || !isDigit(data[1]) {", "if len(data) < 2 || data[0] != 'd' {"),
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
        for name, rel, old, new in MUTATIONS:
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
