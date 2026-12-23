package clean

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// Namespaces written by drawing editors. Their elements and attributes hold
// editor state (window positions, layer names, file paths), and the Adobe and
// RDF blocks hold XMP. Matching is by namespace URL prefix or substring.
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
	svgNamespace = "http://www.w3.org/2000/svg"
	xmlNamespace = "http://www.w3.org/XML/1998/namespace"
)

// cleanSVG rewrites an SVG document from its XML tokens. Comments and processing
// instructions (other than the XML declaration) are dropped. Scripts, metadata
// blocks, editor elements and attributes, and event-handler or javascript:
// attributes are removed. The element and text content that draws the picture,
// and the title and description, are written back with the same names and
// values. Input that uses DTD entities or a non-UTF-8 encoding is refused.
func cleanSVG(j *job, data []byte) ([]byte, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	w := &svgWriter{j: j, dec: dec}
	return w.run(data)
}

// cleanSVGZ decompresses, cleans and recompresses an SVGZ file. The gzip header
// carries no name or time, so the output is the same for the same input.
func cleanSVGZ(j *job, data []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: bad gzip header", ErrMalformed)
	}
	inner, err := io.ReadAll(io.LimitReader(zr, j.opts.MaxDecompressedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: bad gzip stream", ErrMalformed)
	}
	if int64(len(inner)) > j.opts.MaxDecompressedBytes {
		return nil, fmt.Errorf("%w: decompressed size exceeds %d bytes", ErrLimit, j.opts.MaxDecompressedBytes)
	}
	clean, err := cleanSVG(j, inner)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(clean); err != nil {
		return nil, fmt.Errorf("%w: gzip write failed", ErrMalformed)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("%w: gzip write failed", ErrMalformed)
	}
	return buf.Bytes(), nil
}

// svgWriter holds the state of one SVG rewrite: the decoder, the output, the
// namespace prefixes in scope and how deep the walk is.
type svgWriter struct {
	j      *job
	dec    *xml.Decoder
	out    bytes.Buffer
	ns     []map[string]string // prefix to URL per open element
	skip   int                 // depth inside a removed subtree; 0 when writing
	depth  int
	sawSVG bool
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
		if err != nil {
			return nil, fmt.Errorf("%w: SVG is not well-formed XML", ErrMalformed)
		}
		if err := w.token(tok); err != nil {
			return nil, err
		}
	}
	if !w.sawSVG {
		return nil, fmt.Errorf("%w: SVG has no svg root element", ErrUnsupported)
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
			xml.EscapeText(&w.out, t)
		}
	case xml.Comment:
		if w.skip == 0 {
			w.j.remove(KindComment, "SVG comment", 1)
		}
	case xml.ProcInst:
		w.procInst(t)
	case xml.Directive:
		if w.skip == 0 {
			w.j.remove(KindStructure, "SVG DOCTYPE or directive", 1)
		}
	}
	return nil
}

// start handles an opening tag. An element in a removed category starts a
// skipped subtree; its descendants are not written.
func (w *svgWriter) start(t xml.StartElement) error {
	w.depth++
	if w.depth > w.j.opts.MaxDepth {
		return fmt.Errorf("%w: SVG nested more than %d levels", ErrLimit, w.j.opts.MaxDepth)
	}
	scope := map[string]string{}
	if len(w.ns) > 0 {
		for k, v := range w.ns[len(w.ns)-1] {
			scope[k] = v
		}
	}
	for _, a := range t.Attr {
		if a.Name.Space == "xmlns" {
			scope[a.Name.Local] = a.Value
		} else if a.Name.Space == "" && a.Name.Local == "xmlns" {
			scope[""] = a.Value
		}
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
	if w.removedElement(t) {
		w.skip = 1
		return nil
	}
	w.writeStart(t)
	return nil
}

// end handles a closing tag and leaves the namespace scope.
func (w *svgWriter) end(t xml.EndElement) error {
	w.depth--
	w.ns = w.ns[:len(w.ns)-1]
	if w.skip > 0 {
		w.skip--
		return nil
	}
	w.out.WriteString("</")
	w.out.WriteString(w.qname(t.Name))
	w.out.WriteString(">")
	return nil
}

// removedElement decides whether an element and its subtree are dropped.
func (w *svgWriter) removedElement(t xml.StartElement) bool {
	switch {
	case t.Name.Local == "script":
		w.j.remove(KindScript, "SVG script element", 1)
		return true
	case t.Name.Local == "metadata" && (t.Name.Space == "" || t.Name.Space == svgNamespace):
		w.j.remove(KindProvenance, "SVG metadata element", 1)
		return true
	case (t.Name.Local == "title" || t.Name.Local == "desc") && (t.Name.Space == "" || t.Name.Space == svgNamespace):
		// Title and description text is not drawn, and can carry names or notes.
		w.j.remove(KindComment, "SVG "+t.Name.Local+" element", 1)
		return true
	case w.editorURL(t.Name.Space):
		w.j.remove(KindStructure, "SVG editor element "+t.Name.Local, 1)
		return true
	}
	return false
}

// writeStart writes an opening tag with its namespace declarations and the
// attributes that are kept.
func (w *svgWriter) writeStart(t xml.StartElement) {
	w.out.WriteString("<")
	w.out.WriteString(w.qname(t.Name))
	for _, a := range t.Attr {
		if w.dropAttr(a) {
			continue
		}
		w.out.WriteString(" ")
		w.out.WriteString(w.qname(a.Name))
		w.out.WriteString(`="`)
		xml.EscapeText(&w.out, []byte(a.Value))
		w.out.WriteString(`"`)
	}
	w.out.WriteString(">")
}

// dropAttr decides whether an attribute is removed. Event handlers and
// javascript: links are removed as scripts; editor namespaces are removed as
// editor data; namespace declarations for removed namespaces are dropped with
// them.
func (w *svgWriter) dropAttr(a xml.Attr) bool {
	name := strings.ToLower(a.Name.Local)
	if strings.HasPrefix(name, "on") && a.Name.Space == "" {
		w.j.remove(KindScript, "SVG event attribute", 1)
		return true
	}
	if (a.Name.Local == "href") && strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.Value)), "javascript:") {
		w.j.remove(KindScript, "SVG javascript link", 1)
		return true
	}
	if a.Name.Space == "xmlns" && w.editorURL(a.Value) {
		w.j.remove(KindStructure, "SVG editor namespace declaration", 1)
		return true
	}
	if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
		return false
	}
	if w.editorURL(a.Name.Space) {
		w.j.remove(KindStructure, "SVG editor attribute "+a.Name.Local, 1)
		return true
	}
	return false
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
	for i := len(w.ns) - 1; i >= 0; i-- {
		for prefix, url := range w.ns[i] {
			if url == n.Space && prefix != "" {
				return prefix + ":" + n.Local
			}
		}
	}
	return n.Local
}
