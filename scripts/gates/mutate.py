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
    ('ODF XML comments kept', 'clean/odf_xml.go',
     '\t\t\tj.remove(KindComment, part+": XML comment", 1)\n\t\t\treturn true',
     '\t\t\tj.keep(KindComment, part+": XML comment", 1)\n\t\t\treturn false'),
    ('ODF author anonymising disabled', 'clean/odf.go',
     '\t\tif e.is(nsDC, "creator") && e.textContent() != odfAnonAuthor {',
     '\t\tif false && e.is(nsDC, "creator") && e.textContent() != odfAnonAuthor {'),
    ('ODF revision identifiers kept', 'clean/odf.go',
     '\t\t\treturn strings.Contains(strings.ToLower(a.local), "rsid")',
     '\t\t\treturn false && strings.Contains(strings.ToLower(a.local), "rsid")'),
    ('ODF printer settings kept', 'clean/odf.go',
     '\t\tcase "PrinterName", "PrinterSetup", "PrintFaxName":',
     '\t\tcase "NoSuchPrinterSetting":'),
    ('ODF manifest not rebuilt', 'clean/odf.go',
     '\t\tif full == "/" || kept[full] ||',
     '\t\tif true || full == "/" || kept[full] ||'),
    ('ODF unlisted member kept', 'clean/odf.go',
     '\tif !listed[name] {\n\t\tj.remove(KindUnknownBlock, "unlisted member "+name, 1)',
     '\tif false && !listed[name] {\n\t\tj.remove(KindUnknownBlock, "unlisted member "+name, 1)'),
    ('ODF thumbnail kept', 'clean/odf.go',
     '\tcase hasDir(name, "Thumbnails"):',
     '\tcase false && hasDir(name, "Thumbnails"):'),
    ('ODF encrypted manifest accepted', 'clean/odf.go',
     '\tif encrypted {\n\t\treturn nil, fmt.Errorf("%w: OpenDocument members are encrypted", ErrEncrypted)',
     '\tif false && encrypted {\n\t\treturn nil, fmt.Errorf("%w: OpenDocument members are encrypted", ErrEncrypted)'),
    ('XML nesting limit removed', 'clean/odf_xml.go',
     '\t\t\tif len(stack) > xmlMaxDepth {',
     '\t\t\tif false && len(stack) > xmlMaxDepth {'),
    ('EPUB identifier not replaced', 'clean/epub.go',
     '\t\t\t\tc.setText(epubPlaceholderID)\n\t\t\t\tj.remove(KindProvenance, name+": identifier replaced with a placeholder", 1)',
     '\t\t\t\tj.remove(KindProvenance, name+": identifier replaced with a placeholder", 1)'),
    ('EPUB font re-keying skipped', 'clean/epub.go',
     '\t\tif oldKey != nil && string(oldKey) != string(newKey) {',
     '\t\tif false && oldKey != nil && string(oldKey) != string(newKey) {'),
    ('EPUB CSS comments kept', 'clean/epub.go',
     "\t\tcase c == '/' && i+1 < len(s) && s[i+1] == '*':",
     "\t\tcase false && c == '/' && i+1 < len(s) && s[i+1] == '*':"),
    ('EPUB rights.xml accepted', 'clean/epub.go',
     '\tif _, ok := byName["META-INF/rights.xml"]; ok {',
     '\tif _, ok := byName["META-INF/rights.xml"]; ok && false {'),
    # Mutations for the XML policy, the ODF schema check, links, CSS, hidden
    # content and the content-derived identifier.
    ("XML namespace policy off",
     "clean/xml_policy.go",
     "if c.ns != \"\" && !xmlAllowedNS[c.ns] {",
     "if false && c.ns != \"\" && !xmlAllowedNS[c.ns] {"),
    ("ODF schema element check off",
     "clean/xml_policy.go",
     "names, covered := odfSchemaElementNames[e.ns]\n\treturn covered && !names[e.local]",
     "names, covered := odfSchemaElementNames[e.ns]\n\treturn false && covered && !names[e.local]"),
    ("file: links kept",
     "clean/xml_policy.go",
     "case \"http\", \"https\", \"mailto\":",
     "case \"http\", \"https\", \"mailto\", \"file\":"),
    ("unreferenced pictures kept",
     "clean/odf.go",
     "if !ctx.refs[p.m.name] {",
     "if false && !ctx.refs[p.m.name] {"),
    ("hidden content not refused",
     "clean/odf.go",
     "\tif hidden {\n\t\treturn fmt.Errorf(\"%w: %s contains",
     "\tif false && hidden {\n\t\treturn fmt.Errorf(\"%w: %s contains"),
    ("EPUB identifier not from content",
     "clean/epub.go",
     "return cleanEPUBPass(j, data, \"urn:mediaclean:\"+hex.EncodeToString(sum[:16]))",
     "return cleanEPUBPass(j, data, epubPlaceholderID)"),
    ("manifest ids not renamed",
     "clean/epub.go",
     "return nid, true })",
     "return \"\", false })"),
    ("XHTML namespace policy off",
     "clean/epub.go",
     "\txmlNamespacePolicy(j, name, root)\n\tlr := linkRules{dir: path.Dir(name), pkg: ctx.names}",
     "\tlr := linkRules{dir: path.Dir(name), pkg: ctx.names}"),
    ("XHTML link policy off",
     "clean/epub.go",
     "\txmlLinkPolicy(j, name, root, lr)\n\tepubCleanStyles",
     "\tepubCleanStyles"),
    ("CSS url() kept",
     "clean/xml_policy.go",
     "return []byte(\"url()\")",
     "return b"),
    ("creator initials kept",
     "clean/odf.go",
     "if x.is(nsMeta, \"creator-initials\") {",
     "if false && x.is(nsMeta, \"creator-initials\") {"),
    ("ODF hidden sheet kept",
     "clean/odf.go",
     "if v, ok := e.attrVal(nsTable, \"display\"); ok && e.is(nsTable, \"table\") && v == \"false\" {\n\t\t\tadd(\"hidden sheet\")",
     "if v, ok := e.attrVal(nsTable, \"display\"); ok && e.is(nsTable, \"table\") && v == \"never\" {\n\t\t\tadd(\"hidden sheet\")"),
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
