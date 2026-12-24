package clean

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// Namespaces written by drawing editors. Their elements and attributes hold
// editor state (window positions, layer names, file paths), and the Adobe and
// RDF blocks hold XMP. Any namespace that is not SVG, XML or XLink is removed
// with its elements and attributes, so this list is only used to name the
// finding; the allow-list decides what is kept.
var svgEditorNamespaces = []string{
	"http://sodipodi.sourceforge.net/",
	"http://www.inkscape.org/",
	"http://ns.adobe.com/",
	"adobe:ns:meta/",
	"http://www.bohemiancoding.com/sketch/",
	"http://www.serif.com/",
	"http://purl.org/dc/",
	"http://creativecommons.org/",
	"http://www.w3.org/1999/02/22-rdf-syntax-ns#",
}

const (
	svgNamespace   = "http://www.w3.org/2000/svg"
	xmlNamespace   = "http://www.w3.org/XML/1998/namespace"
	xlinkNamespace = "http://www.w3.org/1999/xlink"
)

// svgElementsRemoved are elements dropped with their subtree, in lower case. They
// run code, embed other content types, or carry text that is not drawn. The names
// are matched without case, because an SVG pasted into an HTML page is read by the
// HTML parser, where SCRIPT is a script.
var svgElementsRemoved = map[string]Kind{
	"script":        KindScript,
	"handler":       KindScript,
	"listener":      KindScript,
	"set":           KindScript,
	"iframe":        KindScript,
	"embed":         KindScript,
	"object":        KindScript,
	"foreignobject": KindStructure,
}

// svgElementAllowed reports whether an element can be written: one of the SVG
// elements that draw or that animate a drawing. An unknown element is not drawn by
// a browser, and could mean something in the HTML page the picture is pasted into.
func svgElementAllowed(local string) bool {
	switch local {
	case "style", "animateColor", "cursor", "color-profile", "tref", "altGlyph", "altGlyphDef",
		"altGlyphItem", "glyphRef", "font", "font-face", "font-face-src", "font-face-uri",
		"font-face-format", "font-face-name", "glyph", "missing-glyph", "hkern", "vkern":
		return true
	}
	return svgElementNames[local]
}

// svgAnimationUnsafe reports whether an element animates an attribute that this
// cleaner checks or removes. The animation would set it after the check: a link
// can become a script, and an image can load from a server.
func svgAnimationUnsafe(t xml.StartElement) bool {
	if !strings.HasPrefix(t.Name.Local, "animate") {
		return false
	}
	for _, a := range t.Attr {
		if a.Name.Local != "attributeName" {
			continue
		}
		name := strings.TrimSpace(a.Value)
		if name != "class" && !svgAttributeAllowed[name] && !svgCSSProperty[name] {
			return true
		}
	}
	return false
}

// cleanSVG rewrites an SVG document from its XML tokens. Comments and processing
// instructions (other than the XML declaration) are dropped. Elements outside
// the SVG namespace, scripts, metadata, title and description are removed. The
// attributes are an allow-list (see svg_attr.go); external references (local
// paths, file:, http:, https:) are removed, and embedded raster images are
// cleaned with this package. Input that uses DTD entities or a non-UTF-8
// encoding is refused.
func cleanSVG(j *job, data []byte) ([]byte, error) {
	// A UTF-8 byte order mark is not part of the document (see cleanXML).
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	// A custom property is written only when the output reads it with var().
	// Dropping one can leave another unread, so the pass is repeated with the
	// names the last output reads until that set stops changing. The first pass
	// keeps every custom property. Each later pass can only drop declarations,
	// so the set shrinks and the loop ends.
	allVars := true
	var names map[string]bool
	for round := 0; round < svgVarRounds; round++ {
		if err := j.ctx.Err(); err != nil {
			return nil, err
		}
		trial := j.trial()
		dec, err := newXMLDecoder(j, data)
		if err != nil {
			return nil, err
		}
		w := &svgWriter{j: trial, dec: dec, allVars: allVars, vars: names}
		out, err := w.run(data)
		if err != nil {
			return nil, err
		}
		next := cssVarNames(out)
		if !allVars && sameNames(next, names) {
			j.absorb(trial)
			return out, nil
		}
		allVars, names = false, next
	}
	return nil, fmt.Errorf("%w: SVG custom properties do not settle", ErrLimit)
}

// svgVarRounds caps the passes that settle the custom property set. Each pass
// after the first can only remove names, so a real file needs a few passes.
const svgVarRounds = 16

// sameNames reports whether two name sets hold the same names.
func sameNames(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// svgMark is an open element that was written. For a style element it keeps
// the position where the element starts and its text, so the whole element can
// be removed when the text holds an external reference.
type svgMark struct {
	pos   int
	style bool
	css   []byte
}

// svgWriter holds the state of one SVG rewrite: the decoder, the output, the
// namespace prefixes in scope and how deep the walk is.
type svgWriter struct {
	j   *job
	dec *xml.Decoder
	out bytes.Buffer
	// undeclared is set when a name uses a prefix that no open element declares
	// (see xmlWriter.undeclared).
	undeclared bool
	ns         []*xmlScope // one per open element
	skip       int         // depth inside a removed subtree; 0 when writing
	depth      int
	sawSVG     bool
	// prefixed is set when the root uses a prefix for the SVG namespace. The output
	// writes SVG names without one, so the root then declares the default namespace.
	prefixed bool
	marks    []svgMark // one per written open element
	// allVars and vars say which custom properties the CSS filter may keep
	// (see cleanSVG).
	allVars bool
	vars    map[string]bool
}

// newCSSEnv returns the CSS filter state for one style sheet or attribute.
func (w *svgWriter) newCSSEnv() *cssEnv {
	return &cssEnv{count: w.j.countCSS, allVars: w.allVars, vars: w.vars}
}

// reportCSS records what the CSS filter removed and kept.
func (w *svgWriter) reportCSS(e *cssEnv, where string) {
	for _, d := range e.drops {
		w.j.remove(d.kind, "SVG "+where+": "+d.reason, 1)
	}
	for _, k := range e.keeps {
		w.j.keep(KindStructure, k, 1)
	}
}

// run walks every token and writes the kept ones.
func (w *svgWriter) run(data []byte) ([]byte, error) {
	if err := w.checkDeclaration(data); err != nil {
		return nil, err
	}
	for {
		if err := w.j.tick(); err != nil {
			return nil, err
		}
		tok, err := w.dec.Token()
		if err == io.EOF {
			break
		}
		if stop := w.j.stopped(); err != nil && stop != nil {
			return nil, stop
		}
		if err != nil {
			return nil, fmt.Errorf("%w: SVG is not well-formed XML", ErrMalformed)
		}
		if err := w.j.countNode(tok); err != nil {
			return nil, err
		}
		if err := w.token(tok); err != nil {
			return nil, err
		}
	}
	if !w.sawSVG {
		return nil, fmt.Errorf("%w: SVG has no svg root element", ErrUnsupported)
	}
	if w.undeclared {
		return nil, fmt.Errorf("%w: SVG uses a namespace prefix that no element declares", ErrMalformed)
	}
	return w.out.Bytes(), nil
}

// checkDeclaration refuses DTD-based documents and non-UTF-8 encodings. A DTD
// can declare entities that the rewrite cannot reproduce exactly.
func (w *svgWriter) checkDeclaration(data []byte) error {
	s := skipBOMSpace(data)
	if !bytes.HasPrefix(s, []byte("<?xml")) {
		return nil
	}
	end := bytes.Index(s, []byte("?>"))
	if end < 0 {
		return fmt.Errorf("%w: unterminated XML declaration", ErrMalformed)
	}
	decl := strings.ToLower(string(s[:end]))
	if i := strings.Index(decl, "encoding"); i >= 0 {
		rest := decl[i:]
		if !strings.Contains(rest, "utf-8") && !strings.Contains(rest, "utf8") && !strings.Contains(rest, "us-ascii") {
			return fmt.Errorf("%w: SVG encoding is not UTF-8", ErrUnsupported)
		}
	}
	return nil
}

// token handles one XML token: it writes it or drops it, and tracks the
// namespace scope.
func (w *svgWriter) token(tok xml.Token) error {
	switch t := tok.(type) {
	case xml.StartElement:
		return w.start(t)
	case xml.EndElement:
		return w.end(t)
	case xml.CharData:
		if w.depth == 0 {
			// Outside the root element only white space is allowed, and it is
			// dropped: an escaped newline there would make the file malformed.
			if len(bytes.TrimSpace(t)) != 0 {
				return fmt.Errorf("%w: text outside the SVG root element", ErrMalformed)
			}
			return nil
		}
		if w.skip == 0 {
			// Text of a style element is written when the element closes, after
			// its CSS is filtered; other text is written as it comes.
			if w.inStyle() {
				w.noteStyleText(t)
			} else {
				w.j.xmlText(&w.out, t)
			}
		}
	case xml.Comment:
		if w.skip == 0 {
			w.j.remove(KindComment, "SVG comment", 1)
		}
	case xml.ProcInst:
		w.procInst(t)
	case xml.Directive:
		if err := checkDirective(string(t)); err != nil {
			return err
		}
		if w.skip == 0 {
			w.j.remove(KindStructure, "SVG DOCTYPE or directive", 1)
		}
	}
	return nil
}

// inStyle reports whether the innermost open element is a style element.
func (w *svgWriter) inStyle() bool {
	return len(w.marks) > 0 && w.marks[len(w.marks)-1].style
}

// noteStyleText collects the text of the innermost open style element, so its
// external references can be checked when it closes.
func (w *svgWriter) noteStyleText(t xml.CharData) {
	for i := len(w.marks) - 1; i >= 0; i-- {
		if w.marks[i].style {
			w.marks[i].css = append(w.marks[i].css, t...)
			return
		}
	}
}

// start handles an opening tag. An element in a removed category starts a
// skipped subtree; its descendants are not written.
func (w *svgWriter) start(t xml.StartElement) error {
	w.depth++
	if w.depth > w.j.opts.MaxDepth {
		return fmt.Errorf("%w: SVG nested more than %d levels", ErrLimit, w.j.opts.MaxDepth)
	}
	var scope *xmlScope
	if len(w.ns) > 0 {
		scope = w.ns[len(w.ns)-1]
	}
	scope, err := scope.with(w.j, t.Attr)
	if err != nil {
		return err
	}
	w.ns = append(w.ns, scope)
	if w.skip > 0 {
		w.skip++
		return nil
	}
	if w.depth == 1 {
		if t.Name.Local != "svg" || (t.Name.Space != "" && t.Name.Space != svgNamespace) {
			return fmt.Errorf("%w: SVG root is not svg", ErrUnsupported)
		}
		w.sawSVG = true
	}
	if w.depth == 1 {
		w.prefixed = t.Name.Space == svgNamespace && scope.uri("") != svgNamespace
	} else if w.prefixed && t.Name.Space == "" {
		// The root names SVG with a prefix, so an element without one is not SVG and
		// is not drawn. The output has no prefixes, where it would be.
		w.j.remove(KindUnknownBlock, "SVG element in no namespace", 1)
		w.skip = 1
		return nil
	}
	if w.removedElement(t) {
		w.skip = 1
		return nil
	}
	mark := svgMark{pos: w.out.Len(), style: isSVGName(t.Name, "style")}
	if err := w.writeStart(t); err != nil {
		return err
	}
	w.marks = append(w.marks, mark)
	return nil
}

// isSVGName reports whether a name is the named SVG element, with or without
// the SVG namespace prefix.
func isSVGName(n xml.Name, local string) bool {
	return n.Local == local && (n.Space == "" || n.Space == svgNamespace)
}

// end handles a closing tag and leaves the namespace scope.
func (w *svgWriter) end(t xml.EndElement) error {
	w.depth--
	w.ns = w.ns[:len(w.ns)-1]
	if w.skip > 0 {
		w.skip--
		return nil
	}
	mark := w.marks[len(w.marks)-1]
	w.marks = w.marks[:len(w.marks)-1]
	if mark.style {
		w.writeStyleSheet(mark.css)
	}
	w.out.WriteString("</")
	w.out.WriteString(w.qname(t.Name))
	w.out.WriteString(">")
	return nil
}

// writeStyleSheet writes the filtered text of a style element. Malformed CSS is
// dropped as a whole; nothing of it goes through unfiltered.
func (w *svgWriter) writeStyleSheet(css []byte) {
	env := w.newCSSEnv()
	sheet, err := cssSheetChecked(string(css), env)
	if err != nil {
		w.j.remove(KindUnknownBlock, "SVG style element is malformed CSS (dropped)", 1)
		return
	}
	w.reportCSS(env, "style element")
	if strings.TrimSpace(sheet) != "" {
		w.j.keep(KindStructure, "SVG style rules kept (drawing properties)", 1)
		xml.EscapeText(&w.out, []byte(sheet))
	}
}

// removedElement decides whether an element and its subtree are dropped.
func (w *svgWriter) removedElement(t xml.StartElement) bool {
	switch {
	case isSVGName(t.Name, "metadata"):
		w.j.remove(KindProvenance, "SVG metadata element", 1)
		return true
	case isSVGName(t.Name, "title") || isSVGName(t.Name, "desc"):
		// Title and description text is not drawn, and can carry names or notes.
		w.j.remove(KindComment, "SVG "+t.Name.Local+" element", 1)
		return true
	case w.editorURL(t.Name.Space):
		w.j.remove(KindStructure, "SVG editor element "+t.Name.Local, 1)
		return true
	case t.Name.Space != "" && t.Name.Space != svgNamespace:
		w.j.remove(KindUnknownBlock, "SVG element in another namespace", 1)
		return true
	}
	if kind, ok := svgElementsRemoved[asciiLower(t.Name.Local)]; ok {
		w.j.remove(kind, "SVG element "+t.Name.Local, 1)
		return true
	}
	if !svgElementAllowed(t.Name.Local) {
		w.j.remove(KindUnknownBlock, "SVG element that is not in the allow-list", 1)
		return true
	}
	if svgAnimationUnsafe(t) {
		w.j.remove(KindScript, "SVG animation of a link or another attribute that is not drawn", 1)
		return true
	}
	return false
}

// writeStart writes an opening tag with its namespace declarations and the
// attributes that are kept. It returns an error when an embedded image cannot be
// cleaned, so the whole file is refused rather than written with it.
func (w *svgWriter) writeStart(t xml.StartElement) error {
	w.out.WriteString("<")
	w.out.WriteString(w.qname(t.Name))
	if w.depth == 1 && w.prefixed {
		w.out.WriteString(` xmlns="` + svgNamespace + `"`)
	}
	for _, a := range t.Attr {
		value, keep, err := w.attribute(a)
		if err != nil {
			return err
		}
		if !keep {
			continue
		}
		w.out.WriteString(" ")
		w.out.WriteString(w.qname(a.Name))
		w.out.WriteString(`="`)
		xml.EscapeText(&w.out, []byte(value))
		w.out.WriteString(`"`)
	}
	w.out.WriteString(">")
	return nil
}

// attribute decides whether one attribute is written, and its value. The
// attribute name is checked first (allow-list), then the value (external
// references and embedded images). It returns the value to write.
func (w *svgWriter) attribute(a xml.Attr) (string, bool, error) {
	name := a.Name
	switch {
	case name.Space == "xmlns":
		if a.Value == svgNamespace || a.Value == xlinkNamespace {
			return a.Value, true, nil
		}
		w.j.remove(KindStructure, "SVG namespace declaration for "+name.Local, 1)
		return "", false, nil
	case name.Space == "" && name.Local == "xmlns":
		if a.Value == svgNamespace {
			return a.Value, true, nil
		}
		w.j.remove(KindStructure, "SVG default namespace declaration", 1)
		return "", false, nil
	case name.Space == "":
		return w.plainAttribute(name.Local, a.Value)
	case name.Space == xmlNamespace:
		if name.Local == "space" || name.Local == "lang" {
			w.j.keep(KindStructure, "xml:lang and xml:space attributes (text direction and language)", 1)
			return a.Value, true, nil
		}
		w.j.remove(KindUnknownBlock, "SVG xml:"+name.Local+" attribute", 1)
		return "", false, nil
	case name.Space == xlinkNamespace:
		switch name.Local {
		case "href":
			return w.reference(a.Value, "xlink:href")
		case "show", "actuate", "type":
			return a.Value, true, nil
		}
		w.j.remove(KindUnknownBlock, "SVG xlink:"+name.Local+" attribute", 1)
		return "", false, nil
	}
	if w.editorURL(name.Space) {
		w.j.remove(KindStructure, "SVG editor attribute "+name.Local, 1)
		return "", false, nil
	}
	w.j.remove(KindUnknownBlock, "SVG attribute in another namespace", 1)
	return "", false, nil
}

// plainAttribute applies the allow-list to an attribute without a namespace.
// Event handlers and data-* attributes have their own findings.
func (w *svgWriter) plainAttribute(local, value string) (string, bool, error) {
	lower := strings.ToLower(local)
	switch {
	case strings.HasPrefix(lower, "on"):
		w.j.remove(KindScript, "SVG event attribute", 1)
		return "", false, nil
	case strings.HasPrefix(lower, "data-"):
		w.j.remove(KindUserData, "SVG data-* attribute", 1)
		return "", false, nil
	case strings.HasPrefix(lower, "aria-") || lower == "role":
		w.j.keep(KindStructure, "aria and role attributes (accessibility, kept as written)", 1)
		return value, true, nil
	case lower == "style":
		env := w.newCSSEnv()
		decls, err := cssDeclarations(value, env)
		if err != nil {
			w.j.remove(KindUnknownBlock, "SVG style attribute is malformed CSS (dropped)", 1)
			return "", false, nil
		}
		w.reportCSS(env, "style attribute")
		if len(decls) == 0 {
			return "", false, nil
		}
		w.j.keep(KindStructure, "SVG style declarations kept (drawing properties)", 1)
		return strings.Join(decls, ";"), true, nil
	case lower == "class":
		w.j.keep(KindStructure, "class attribute (names are kept as written, not renamed, see Known limits)", 1)
		return value, true, nil
	case lower == "id":
		w.j.keep(KindStructure, "id attributes (fragment references; not renamed, see Known limits)", 1)
		return value, true, nil
	case lower == "href":
		return w.reference(value, "href")
	case !svgAttributeAllowed[local]:
		w.j.remove(KindUnknownBlock, "SVG attribute "+local+" is not in the allow-list", 1)
		return "", false, nil
	}
	if cssValueIsLocal(value) {
		if lower == "font-family" {
			w.j.keep(KindStructure, "font-family names kept (free text)", 1)
		}
		return value, true, nil
	}
	w.j.remove(KindProvenance, "SVG attribute "+local+" with an external reference", 1)
	return "", false, nil
}

// reference checks a value that names another resource (href, xlink:href). A
// fragment is kept. A raster data: URI is cleaned and written back. Anything
// else (a local path, file:, http:, https:) is removed.
func (w *svgWriter) reference(value, what string) (string, bool, error) {
	v := strings.TrimSpace(value)
	switch classifyReference(v) {
	case refLocal:
		return v, true, nil
	case refExternal:
		if w.j.localRef != nil && w.j.localRef(v) {
			return v, true, nil
		}
	case refRaster:
		out, err := w.cleanEmbeddedImage(v)
		if err != nil {
			return "", false, err
		}
		return out, true, nil
	}
	w.j.remove(KindProvenance, "SVG "+what+" to an external file or URL", 1)
	return "", false, nil
}

// refKind is what a reference value points at.
type refKind int

const (
	refLocal    refKind = iota // a fragment of this document, or empty
	refRaster                  // a base64 data: URI of a raster image
	refExternal                // anything else
)

// svgRasterMIME lists the data: types that are cleaned and kept. Each one must be
// a format this package cleans.
var svgRasterMIME = map[string]Format{
	"image/png":  FormatPNG,
	"image/jpeg": FormatJPEG,
	"image/gif":  FormatGIF,
	"image/webp": FormatWebP,
	"image/bmp":  FormatBMP,
}

// classifyReference decides what a reference points at. Only fragments and
// base64 raster data: URIs are local; everything else leaves the file.
func classifyReference(v string) refKind {
	if v == "" || strings.HasPrefix(v, "#") {
		return refLocal
	}
	lower := strings.ToLower(v)
	if !strings.HasPrefix(lower, "data:") {
		return refExternal
	}
	comma := strings.IndexByte(v, ',')
	if comma < 0 {
		return refExternal
	}
	head := strings.ToLower(v[len("data:"):comma])
	mime, params, _ := strings.Cut(head, ";")
	if params != "base64" {
		return refExternal
	}
	if _, ok := svgRasterMIME[mime]; !ok {
		return refExternal
	}
	return refRaster
}

// cleanEmbeddedImage decodes a raster data: URI, cleans the picture with this
// package, and returns the URI with the cleaned bytes. The findings of the
// picture are added to this file's report with an "embedded image" location.
// A picture that cannot be cleaned refuses the whole SVG.
func (w *svgWriter) cleanEmbeddedImage(v string) (string, error) {
	comma := strings.IndexByte(v, ',')
	head := strings.ToLower(v[len("data:"):comma])
	mime, _, _ := strings.Cut(head, ";")
	raw, err := base64.StdEncoding.DecodeString(stripSpace(v[comma+1:]))
	if err != nil {
		return "", fmt.Errorf("%w: embedded image is not valid base64", ErrMalformed)
	}
	// The type is checked first, so an archive called a picture is not opened. The
	// picture uses the limits of this call: an SVG can hold thousands of pictures.
	format, err := detect(w.j, raw)
	if err == nil && format != svgRasterMIME[mime] {
		return "", fmt.Errorf("%w: embedded image content is not %s", ErrUnsupported, mime)
	}
	var out []byte
	var sub *job
	if err == nil {
		out, sub, err = cleanEmbedded(w.j, raw)
	}
	if stop := w.j.stopped(); stop != nil {
		return "", stop
	}
	if err != nil {
		return "", fmt.Errorf("%w: embedded image cannot be cleaned: %v", ErrUnsupported, err)
	}
	for _, f := range sub.removed {
		w.j.remove(f.Kind, "embedded image: "+f.Location, f.Count)
	}
	for _, f := range sub.kept {
		w.j.keep(f.Kind, "embedded image: "+f.Location, f.Count)
	}
	w.j.keep(KindStructure, "embedded raster image kept after cleaning", 1)
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(out), nil
}

// stripSpace removes white space from a base64 payload.
func stripSpace(s string) string {
	return strings.Join(strings.Fields(s), "")
}

// editorURL reports whether a namespace URL belongs to a drawing editor or to
// metadata, and so should be removed.
func (w *svgWriter) editorURL(url string) bool {
	if url == "" {
		return false
	}
	for _, p := range svgEditorNamespaces {
		if strings.HasPrefix(url, p) || strings.Contains(url, p) {
			return true
		}
	}
	return false
}

// procInst keeps the XML declaration and drops other processing instructions.
func (w *svgWriter) procInst(t xml.ProcInst) {
	if w.skip > 0 {
		return
	}
	if t.Target == "xml" {
		w.out.WriteString("<?xml ")
		w.out.Write(t.Inst)
		w.out.WriteString("?>")
		return
	}
	w.j.remove(KindScript, "SVG processing instruction "+t.Target, 1)
}

// qname writes a name with the prefix that is in scope for its namespace URL. A
// name in no namespace has no prefix.
func (w *svgWriter) qname(n xml.Name) string {
	if n.Space == "" || n.Space == "xmlns" && n.Local == "" {
		return n.Local
	}
	if n.Space == "xmlns" {
		return "xmlns:" + n.Local
	}
	if n.Space == svgNamespace {
		return n.Local
	}
	if n.Space == xmlNamespace {
		return "xml:" + n.Local
	}
	if len(w.ns) > 0 {
		if p, ok := w.ns[len(w.ns)-1].prefix[n.Space]; ok {
			return p + ":" + n.Local
		}
	}
	w.undeclared = true
	return n.Local
}
