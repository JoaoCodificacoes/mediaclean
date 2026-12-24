package clean

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"sort"
	"strings"
	"unicode/utf8"
)

// metadataVocab maps the namespace URLs of metadata vocabularies to the kind of
// finding their removal is reported as. Elements and attributes in these
// namespaces are dropped with their content. Anything else is content of an
// unknown vocabulary and is kept.
var metadataVocab = map[string]Kind{
	"http://www.w3.org/1999/02/22-rdf-syntax-ns#":        KindXMP,
	"http://purl.org/dc/elements/1.1/":                   KindXMP,
	"http://purl.org/dc/terms/":                          KindXMP,
	"http://creativecommons.org/ns#":                     KindXMP,
	"adobe:ns:meta/":                                     KindXMP,
	"http://ns.adobe.com/xap/1.0/":                       KindXMP,
	"http://ns.adobe.com/xap/1.0/mm/":                    KindXMP,
	"http://ns.adobe.com/xap/1.0/rights/":                KindXMP,
	"http://ns.adobe.com/xap/1.0/bj/":                    KindXMP,
	"http://ns.adobe.com/exif/1.0/":                      KindXMP,
	"http://ns.adobe.com/tiff/1.0/":                      KindXMP,
	"http://ns.adobe.com/photoshop/1.0/":                 KindXMP,
	"http://ns.adobe.com/camera-raw-settings/1.0/":       KindXMP,
	"http://ns.adobe.com/xmp/1.0/DynamicMedia/":          KindXMP,
	"http://iptc.org/std/Iptc4xmpCore/1.0/xmlns/":        KindIPTC,
	"http://www.inkscape.org/namespaces/inkscape":        KindSoftware,
	"http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd": KindSoftware,
	"http://ns.adobe.com/AdobeIllustrator/10.0/":         KindSoftware,
	"http://ns.adobe.com/Graphs/1.0/":                    KindSoftware,
	"http://ns.adobe.com/AdobeSVGViewerExtensions/3.0/":  KindSoftware,
	"http://ns.adobe.com/Variables/1.0/":                 KindSoftware,
	"http://ns.adobe.com/SaveForWeb/1.0/":                KindSoftware,
	"http://ns.adobe.com/Extensibility/1.0/":             KindSoftware,
	"http://ns.adobe.com/Flows/1.0/":                     KindSoftware,
	"http://ns.adobe.com/ImageReplacement/1.0/":          KindSoftware,
	"http://ns.adobe.com/GenericCustomNamespace/1.0/":    KindSoftware,
	"http://ns.adobe.com/XPath/1.0/":                     KindSoftware,
	"http://www.bohemiancoding.com/sketch/ns":            KindSoftware,
}

// xmlStandardSpaces are namespaces whose attributes are part of XML itself, so
// they are kept and not counted as an unknown vocabulary.
var xmlStandardSpaces = map[string]bool{
	xmlNamespace: true,
	"http://www.w3.org/2001/XMLSchema-instance": true,
}

// xmlWriter rewrites a generic XML document token by token. The output keeps the
// namespace prefixes the input used, found from the scope of each element.
type xmlWriter struct {
	j        *job
	dec      *xml.Decoder
	out      bytes.Buffer
	scopes   []*xmlScope // one per open element
	names    []string    // written name of each open element ("" when dropped)
	cut      int         // open elements inside a removed subtree (their content is dropped)
	sawRoot  bool
	rootGone bool // the root element is a metadata element and was removed
	rootDone bool
	vocab    map[string]int // unknown vocabulary -> names kept
	// undeclared is set when a name uses a prefix that no open element declares.
	// Such a name cannot be written with its prefix, so the document is refused.
	undeclared bool
}

// cleanXML rewrites an XML document. The allow-list keeps the XML structure and
// the content of unknown vocabularies. Known metadata vocabularies are removed,
// comments and most processing instructions are dropped, and DTDs with entities
// or an internal subset are refused.
func cleanXML(j *job, data []byte) ([]byte, error) {
	// A UTF-8 byte order mark is not part of the document. It is dropped here, as
	// the CSS and SVG cleaners drop it, so the output reads back as XML.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if enc, bad := xmlEncodingProblem(skipBOMSpace(data)); bad {
		return nil, fmt.Errorf("%w: XML encoding %q is not UTF-8", ErrUnsupported, enc)
	}
	dec, err := newXMLDecoder(j, data)
	if err != nil {
		return nil, err
	}
	w := &xmlWriter{j: j, dec: dec, vocab: map[string]int{}}
	for {
		if err := j.tick(); err != nil {
			return nil, err
		}
		tok, err := w.dec.Token()
		if err == io.EOF {
			break
		}
		if stop := j.stopped(); err != nil && stop != nil {
			return nil, stop
		}
		if err != nil {
			return nil, fmt.Errorf("%w: XML is not well-formed", ErrMalformed)
		}
		if err := j.countNode(tok); err != nil {
			return nil, err
		}
		if err := w.token(tok); err != nil {
			return nil, err
		}
	}
	if !w.sawRoot || len(w.scopes) != 0 {
		return nil, fmt.Errorf("%w: XML has no complete root element", ErrMalformed)
	}
	if w.rootGone {
		return nil, fmt.Errorf("%w: the root element is a metadata element; nothing would be left", ErrUnsupported)
	}
	if w.undeclared {
		return nil, fmt.Errorf("%w: XML uses a namespace prefix that no element declares", ErrMalformed)
	}
	w.reportVocab()
	return w.out.Bytes(), nil
}

// reportVocab lists the unknown vocabularies that were kept, in a fixed order.
func (w *xmlWriter) reportVocab() {
	keys := make([]string, 0, len(w.vocab))
	for k := range w.vocab {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		name := k
		if name == "" {
			name = "(no namespace)"
		}
		w.j.keep(KindStructure, fmt.Sprintf("XML content of vocabulary %s kept as the user's data: %d elements and attributes", name, w.vocab[k]), w.vocab[k])
	}
}

func (w *xmlWriter) token(tok xml.Token) error {
	switch t := tok.(type) {
	case xml.StartElement:
		return w.start(t)
	case xml.EndElement:
		w.end()
	case xml.CharData:
		if len(w.scopes) == 0 {
			if len(bytes.TrimSpace(t)) != 0 {
				return fmt.Errorf("%w: text outside the XML root element", ErrMalformed)
			}
			return nil
		}
		if w.cut == 0 {
			w.j.xmlText(&w.out, t)
		}
	case xml.Comment:
		if w.cut == 0 {
			w.j.remove(KindComment, "XML comment", 1)
		}
	case xml.ProcInst:
		return w.procInst(t)
	case xml.Directive:
		return w.directive(t)
	}
	return nil
}

// directive refuses a DTD with entities, attribute defaults or an internal subset:
// those change the text the document holds. A plain DOCTYPE is dropped and reported.
func (w *xmlWriter) directive(t xml.Directive) error {
	if err := checkDirective(string(t)); err != nil {
		return err
	}
	if w.cut == 0 {
		w.j.remove(KindStructure, "XML DOCTYPE", 1)
	}
	return nil
}

// procInst keeps the XML declaration (after an encoding check), and an
// xml-stylesheet whose target is a relative path. Other processing instructions
// are dropped.
func (w *xmlWriter) procInst(t xml.ProcInst) error {
	if w.cut > 0 {
		return nil
	}
	inst := string(t.Inst)
	switch t.Target {
	case "xml":
		w.out.WriteString("<?xml " + inst + "?>")
	case "xml-stylesheet":
		href := pseudoAttr(inst, "href")
		if relativeTarget(href) {
			w.out.WriteString("<?xml-stylesheet " + inst + "?>")
			w.j.keep(KindStructure, "XML xml-stylesheet with a relative target kept", 1)
		} else {
			w.j.remove(KindScript, "XML xml-stylesheet with an external or missing target", 1)
		}
	default:
		w.j.remove(KindScript, "XML processing instruction "+t.Target, 1)
	}
	return nil
}

// pseudoAttr returns the quoted value of a pseudo-attribute such as href="x" in a
// processing instruction, or "" if it is absent.
func pseudoAttr(inst, name string) string {
	i := strings.Index(inst, name+"=")
	if i < 0 {
		return ""
	}
	rest := inst[i+len(name)+1:]
	if len(rest) == 0 || (rest[0] != '"' && rest[0] != '\'') {
		return ""
	}
	end := strings.IndexByte(rest[1:], rest[0])
	if end < 0 {
		return ""
	}
	return rest[1 : 1+end]
}

// relativeTarget reports whether a stylesheet target is a plain relative path:
// no scheme, no absolute or network path, no backslash, no parent step.
func relativeTarget(v string) bool {
	if v == "" || strings.ContainsAny(v, ":\\") || strings.HasPrefix(v, "/") || strings.Contains(v, "..") {
		return false
	}
	return true
}

func (w *xmlWriter) start(t xml.StartElement) error {
	if len(w.scopes) == 0 && w.rootDone {
		return fmt.Errorf("%w: XML has more than one root element", ErrMalformed)
	}
	if len(w.scopes)+1 > w.j.opts.MaxDepth {
		return fmt.Errorf("%w: XML nested more than %d levels", ErrLimit, w.j.opts.MaxDepth)
	}
	var scope *xmlScope
	if n := len(w.scopes); n > 0 {
		scope = w.scopes[n-1]
	}
	scope, err := scope.with(w.j, t.Attr)
	if err != nil {
		return err
	}
	w.scopes = append(w.scopes, scope)
	if len(w.scopes) == 1 {
		w.sawRoot = true
	}
	if w.cut > 0 {
		w.cut++
		w.names = append(w.names, "")
		return nil
	}
	if kind, meta := metadataVocab[t.Name.Space]; meta {
		if len(w.scopes) == 1 {
			w.rootGone = true
		}
		w.j.remove(kind, "XML element of a metadata vocabulary "+w.qname(t.Name, scope, true), 1)
		w.cut++
		w.names = append(w.names, "")
		return nil
	}
	if strings.EqualFold(t.Name.Local, "script") && !w.script("XML script element") {
		if len(w.scopes) == 1 {
			w.rootGone = true
		}
		w.cut++
		w.names = append(w.names, "")
		return nil
	}
	name := w.qname(t.Name, scope, true)
	w.names = append(w.names, name)
	w.countVocab(t.Name.Space)
	w.out.WriteString("<" + name)
	for _, a := range t.Attr {
		if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
			if kind, meta := metadataVocab[a.Value]; meta {
				w.j.remove(kind, "XML namespace declaration of a metadata vocabulary", 1)
				continue
			}
			w.writeAttr(a, scope)
			continue
		}
		if kind, meta := metadataVocab[a.Name.Space]; meta {
			w.j.remove(kind, "XML attribute of a metadata vocabulary "+w.qname(a.Name, scope, false), 1)
			continue
		}
		if xmlScriptAttr(a) && !w.script("XML attribute that holds a script") {
			continue
		}
		if a.Name.Space != "" {
			if _, std := xmlStandardSpaces[a.Name.Space]; !std {
				w.countVocab(a.Name.Space)
			}
		} else {
			w.countVocab("")
		}
		w.writeAttr(a, scope)
	}
	w.out.WriteString(">")
	return nil
}

// script reports a script and returns whether it stays. A document of an unknown
// vocabulary may need it, so it is kept and listed, and removed only on request.
func (w *xmlWriter) script(what string) bool {
	if w.j.opts.RemoveHiddenContent {
		w.j.remove(KindScript, what, 1)
		return false
	}
	w.j.keep(KindScript, what+" kept (it can run when the document is opened)", 1)
	return true
}

// xmlScriptAttr reports whether an attribute is an event handler of HTML or SVG, or
// a link that runs a script (javascript:, vbscript:, or a data: document that can hold
// one; a data: image is not).
func xmlScriptAttr(a xml.Attr) bool {
	name := asciiLower(a.Name.Local)
	for _, p := range []string{"onload", "onunload", "onbeforeunload", "onclick", "ondblclick", "onerror", "onmouse", "onfocus",
		"onblur", "onkey", "onpointer", "ontouch", "ondrag", "ondrop", "onanimation", "ontransition", "ontoggle", "onbegin",
		"onend", "onrepeat", "onactivate", "onwheel", "onscroll", "onsubmit", "onchange", "oninput", "onpage", "onhash", "onmessage"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	// A browser ignores control characters and spaces in the scheme.
	link := asciiLower(strings.Map(func(r rune) rune {
		if r <= ' ' {
			return -1
		}
		return r
	}, a.Value[:min(len(a.Value), 200)]))
	return strings.HasPrefix(link, "javascript:") || strings.HasPrefix(link, "vbscript:") ||
		strings.HasPrefix(link, "data:") && (!strings.HasPrefix(link, "data:image/") || strings.HasPrefix(link, "data:image/svg"))
}

// writeAttr writes one attribute with its value escaped.
func (w *xmlWriter) writeAttr(a xml.Attr, scope *xmlScope) {
	w.out.WriteString(" " + w.qname(a.Name, scope, false) + `="`)
	xml.EscapeText(&w.out, []byte(a.Value))
	w.out.WriteString(`"`)
}

// countVocab counts a kept name in an unknown vocabulary. The XML namespace and
// the schema-instance namespace are standard and not counted.
func (w *xmlWriter) countVocab(space string) {
	if _, std := xmlStandardSpaces[space]; std {
		return
	}
	w.vocab[space]++
}

func (w *xmlWriter) end() {
	n := len(w.scopes)
	name := w.names[n-1]
	w.scopes = w.scopes[:n-1]
	w.names = w.names[:n-1]
	if w.cut > 0 {
		w.cut--
		return
	}
	w.out.WriteString("</" + name + ">")
	if n == 1 {
		w.rootDone = true
	}
}

// qname writes a name with a prefix that the element's scope binds to its
// namespace URL. Elements may use the default namespace; attributes may not.
// The first one in sorted order is used, so the output is deterministic.
func (w *xmlWriter) qname(n xml.Name, scope *xmlScope, element bool) string {
	switch {
	case n.Space == "":
		return n.Local
	case n.Space == "xmlns":
		return "xmlns:" + n.Local
	case n.Space == xmlNamespace:
		return "xml:" + n.Local
	}
	if element && scope.uri("") == n.Space {
		return n.Local
	}
	if p, ok := scope.prefix[n.Space]; ok {
		return p + ":" + n.Local
	}
	w.undeclared = true
	return n.Local
}

// xmlText writes text escaped for XML. It writes in parts, so that a long text stops when
// the context is done; Clean then returns the error of the context.
func (j *job) xmlText(w *bytes.Buffer, text []byte) {
	const part = 1 << 20
	for len(text) > part && j.ctx.Err() == nil {
		n := part
		for n > part-utf8.UTFMax && !utf8.RuneStart(text[n]) {
			n--
		}
		_ = xml.EscapeText(w, text[:n])
		text = text[n:]
	}
	if len(text) <= part {
		_ = xml.EscapeText(w, text)
	}
}

// maxTagAttrs is the most attributes one start tag may have. Real tags have a few
// dozen. The standard decoder reads a whole tag into memory before it returns it, at
// many times the size it has in the file.
const maxTagAttrs = 100000

// newXMLDecoder starts a pass over a document, which is charged to the call. It refuses
// a start tag with more than maxTagAttrs attributes.
func newXMLDecoder(j *job, data []byte) (*xml.Decoder, error) {
	if err := j.reuse(int64(len(data))); err != nil {
		return nil, err
	}
	if xmlTagTooLong(data, maxTagAttrs) {
		return nil, fmt.Errorf("%w: XML element with more than %d attributes", ErrLimit, maxTagAttrs)
	}
	// The decoder reads a long text to its end before it returns, so its reader stops
	// when the context is done.
	dec := xml.NewDecoder(ctxReader{j.ctx, bytes.NewReader(data)})
	dec.Strict = true
	return dec, nil
}

// xmlTagTooLong reports whether a tag of the document has more than limit quoted values.
func xmlTagTooLong(data []byte, limit int) bool {
	for {
		i := bytes.IndexByte(data, '<')
		if i < 0 {
			return false
		}
		data = data[i:]
		end := ""
		switch {
		case bytes.HasPrefix(data, []byte("<!--")):
			end = "-->"
		case bytes.HasPrefix(data, []byte("<![CDATA[")):
			end = "]]>"
		}
		if end != "" {
			if i = bytes.Index(data, []byte(end)); i < 0 {
				return false
			}
			data = data[i:]
			continue
		}
		values := 0
		for data = data[1:]; ; values++ {
			if values > limit {
				return true
			}
			i = bytes.IndexAny(data, `"'>`)
			if i < 0 {
				return false
			}
			quote := data[i]
			data = data[i+1:]
			if quote == '>' {
				break
			}
			if i = bytes.IndexByte(data, quote); i < 0 {
				return false
			}
			data = data[i+1:]
		}
	}
}

// xmlScope is the namespace prefixes in scope of an element. An element that declares
// none uses the scope of its parent, so prefixes cost nothing on the elements in them.
type xmlScope struct {
	uris   map[string]string // prefix to URI; "" is the default namespace
	prefix map[string]string // URI to its first prefix in sorted order, without ""
}

// uri returns the namespace of a prefix, or "".
func (s *xmlScope) uri(prefix string) string {
	if s == nil {
		return ""
	}
	return s.uris[prefix]
}

// scopeEntrySize is about what one prefix takes in the maps of a scope.
const scopeEntrySize = 64

// with returns the scope of an element with these attributes inside s, which is nil for
// the root. A new scope copies the old one, which is charged to the call: thousands of
// prefixes copied for thousands of elements take minutes.
func (s *xmlScope) with(j *job, attrs []xml.Attr) (*xmlScope, error) {
	next := s
	for _, a := range attrs {
		if a.Name.Space != "xmlns" && (a.Name.Space != "" || a.Name.Local != "xmlns") {
			continue
		}
		if next == s {
			next = &xmlScope{uris: map[string]string{}}
			if s != nil {
				if err := j.reuse(int64(len(s.uris)) * scopeEntrySize); err != nil {
					return nil, err
				}
				maps.Copy(next.uris, s.uris)
			}
		}
		if a.Name.Space == "xmlns" {
			next.uris[a.Name.Local] = a.Value
		} else {
			next.uris[""] = a.Value
		}
	}
	if next == nil {
		return &xmlScope{}, nil
	}
	if next != s {
		next.prefix = make(map[string]string, len(next.uris))
		for p, uri := range next.uris {
			if old, ok := next.prefix[uri]; p != "" && (!ok || p < old) {
				next.prefix[uri] = p
			}
		}
	}
	return next, nil
}

// detectXML reports whether data is a well-formed XML document: after an optional
// BOM and white space it starts with '<', and the whole document decodes with the
// strict standard parser. Documents already known as SVG are checked first by
// the caller.
func detectXML(j *job, data []byte) bool {
	s := skipBOMSpace(data)
	if len(s) == 0 || s[0] != '<' {
		return false
	}
	if _, bad := xmlEncodingProblem(s); bad {
		// A declared non-UTF-8 encoding is XML too: it is recognised here so the
		// cleaner refuses it with a reason, rather than as an unknown format.
		return true
	}
	if xmlTagTooLong(s, maxTagAttrs) {
		return false
	}
	dec := xml.NewDecoder(ctxReader{j.ctx, bytes.NewReader(s)})
	dec.Strict = true
	seen := false
	for {
		tok, err := dec.Token()
		if j.countNode(tok) != nil {
			return false // detect returns the limit
		}
		if err == io.EOF {
			return seen
		}
		if err != nil {
			return false
		}
		if _, ok := tok.(xml.StartElement); ok {
			seen = true
		}
	}
}

// xmlEncodingProblem reads the encoding named in a leading XML declaration. It
// returns the name and true when the name is not UTF-8 or US-ASCII.
func xmlEncodingProblem(s []byte) (string, bool) {
	if !bytes.HasPrefix(s, []byte("<?xml")) {
		return "", false
	}
	enc := pseudoAttr(string(s[:min(len(s), 200)]), "encoding")
	if enc == "" {
		return "", false
	}
	switch strings.ToLower(enc) {
	case "utf-8", "utf8", "us-ascii":
		return enc, false
	}
	return enc, true
}

// checkDirective refuses a DOCTYPE with an internal subset: the part in square
// brackets can declare entities and attribute defaults, which change what the
// document means. A DOCTYPE with only a public or system identifier is accepted
// (its identifiers are text, and the cleaner drops the DOCTYPE), even when an
// identifier contains a word such as ENTITY.
func checkDirective(s string) error {
	if strings.Contains(s, "[") {
		return fmt.Errorf("%w: XML DTD has an internal subset (entity or attribute declarations)", ErrUnsupported)
	}
	return nil
}
