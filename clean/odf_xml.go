package clean

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// xmlMaxDepth bounds element nesting in the XML trees this package builds. A
// deeper document is refused with ErrLimit before it can exhaust the stack.
const xmlMaxDepth = 256

// Namespace URIs used by the OpenDocument and EPUB cleaners.
const (
	nsXML        = "http://www.w3.org/XML/1998/namespace"
	nsXMLNS      = "http://www.w3.org/2000/xmlns/"
	nsOffice     = "urn:oasis:names:tc:opendocument:xmlns:office:1.0"
	nsMeta       = "urn:oasis:names:tc:opendocument:xmlns:meta:1.0"
	nsDC         = "http://purl.org/dc/elements/1.1/"
	nsConfig     = "urn:oasis:names:tc:opendocument:xmlns:config:1.0"
	nsText       = "urn:oasis:names:tc:opendocument:xmlns:text:1.0"
	nsTable      = "urn:oasis:names:tc:opendocument:xmlns:table:1.0"
	nsPresent    = "urn:oasis:names:tc:opendocument:xmlns:presentation:1.0"
	nsScript     = "http://openoffice.org/2000/script"
	nsManifest   = "urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"
	nsOPF        = "http://www.idpf.org/2007/opf"
	nsXHTML      = "http://www.w3.org/1999/xhtml"
	nsXMLEnc     = "http://www.w3.org/2001/04/xmlenc#"
	nsOCF        = "urn:oasis:names:tc:opendocument:xmlns:container"
	nsNCX        = "http://www.daisy.org/z3986/2005/ncx/"
	nsSVG        = "http://www.w3.org/2000/svg"
	nsIDPFEmbed  = "http://www.idpf.org/2008/embedding"
	nsDCTerms    = "http://purl.org/dc/terms/"
	nsXLink      = "http://www.w3.org/1999/xlink"
	nsStyle      = "urn:oasis:names:tc:opendocument:xmlns:style:1.0"
	nsDraw       = "urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
	nsChart      = "urn:oasis:names:tc:opendocument:xmlns:chart:1.0"
	nsDr3d       = "urn:oasis:names:tc:opendocument:xmlns:dr3d:1.0"
	nsForm       = "urn:oasis:names:tc:opendocument:xmlns:form:1.0"
	nsODFScript  = "urn:oasis:names:tc:opendocument:xmlns:script:1.0"
	nsNumber     = "urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"
	nsAnim       = "urn:oasis:names:tc:opendocument:xmlns:animation:1.0"
	nsSMILCompat = "urn:oasis:names:tc:opendocument:xmlns:smil-compatible:1.0"
	nsSVGCompat  = "urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"
	nsFO         = "urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0"
	nsDB         = "urn:oasis:names:tc:opendocument:xmlns:database:1.0"
	nsLOExt      = "urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"
	nsCalcExt    = "urn:org:documentfoundation:names:experimental:calc:xmlns:calcext:1.0"
	nsOOo2009    = "http://openoffice.org/2009/office"
	nsOOo2004    = "http://openoffice.org/2004/office"
	nsOPS        = "http://www.idpf.org/2007/ops"
	nsSMIL       = "http://www.w3.org/ns/SMIL"
	nsMathML     = "http://www.w3.org/1998/Math/MathML"
	nsCML        = "http://www.xml-cml.org/schema"
)

// xkind is the kind of one node of an XML tree.
type xkind uint8

const (
	xElem xkind = iota
	xText
	xComment
	xPI
	xDirective
)

// xattr is one attribute. name is the qualified name as written in the file;
// ns and local are the resolved namespace URI and local name.
type xattr struct {
	name  string
	ns    string
	local string
	value string
}

// xnode is a node of an XML tree. Names are kept exactly as written (prefix
// included), so a tree that is not edited serialises to the same names.
type xnode struct {
	kind  xkind
	name  string // qualified name for elements, target for processing instructions
	ns    string // resolved namespace URI for elements
	local string
	attrs []xattr
	text  string // text, comment body, processing instruction data, directive body
	kids  []*xnode
}

// qname joins a prefix and a local name as written in the file.
func qname(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// parseXML builds the tree of data. Only the predefined entities and character
// references are decoded: the decoder is never given an entity table, so no
// DTD can declare one, and no external resource is ever fetched. A DOCTYPE is
// kept as a directive for the caller to decide about. Nesting, element count
// and namespace prefixes are checked as the tree is built.
func parseXML(j *job, data []byte) (*xnode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	top := &xnode{kind: xElem}
	stack := []*xnode{top}
	scopes := []map[string]string{{"xml": nsXML}}
	ticks := 0
	for {
		// The entry limit applies to each document, so a package with many
		// parts is not refused for the sum of their sizes.
		ticks++
		if ticks > j.opts.MaxEntries {
			return nil, fmt.Errorf("%w: XML has more than %d nodes", ErrLimit, j.opts.MaxEntries)
		}
		if ticks&1023 == 0 {
			if err := j.ctx.Err(); err != nil {
				return nil, err
			}
		}
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: XML: %v", ErrMalformed, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if len(stack) > xmlMaxDepth {
				return nil, fmt.Errorf("%w: XML nested deeper than %d", ErrLimit, xmlMaxDepth)
			}
			scope := make(map[string]string, len(scopes[len(scopes)-1])+2)
			for k, v := range scopes[len(scopes)-1] {
				scope[k] = v
			}
			for _, a := range t.Attr {
				switch {
				case a.Name.Space == "xmlns":
					scope[a.Name.Local] = a.Value
				case a.Name.Space == "" && a.Name.Local == "xmlns":
					scope[""] = a.Value
				}
			}
			el, err := newXElem(t, scope)
			if err != nil {
				return nil, err
			}
			parent := stack[len(stack)-1]
			parent.kids = append(parent.kids, el)
			stack = append(stack, el)
			scopes = append(scopes, scope)
		case xml.EndElement:
			top := stack[len(stack)-1]
			if qname(t.Name) != top.name {
				return nil, fmt.Errorf("%w: XML end tag %q does not match", ErrMalformed, qname(t.Name))
			}
			stack = stack[:len(stack)-1]
			scopes = scopes[:len(scopes)-1]
		case xml.CharData:
			addXNode(stack, &xnode{kind: xText, text: string(t)})
		case xml.Comment:
			addXNode(stack, &xnode{kind: xComment, text: string(t)})
		case xml.ProcInst:
			addXNode(stack, &xnode{kind: xPI, name: t.Target, text: string(t.Inst)})
		case xml.Directive:
			addXNode(stack, &xnode{kind: xDirective, text: string(t)})
		}
	}
	if len(stack) != 1 {
		return nil, fmt.Errorf("%w: XML element is not closed", ErrMalformed)
	}
	if !hasXElement(top) {
		return nil, fmt.Errorf("%w: XML has no root element", ErrMalformed)
	}
	return top, nil
}

// newXElem converts one start element, resolving its prefixes in scope. An
// undeclared prefix or a repeated attribute is malformed XML.
func newXElem(t xml.StartElement, scope map[string]string) (*xnode, error) {
	el := &xnode{kind: xElem, name: qname(t.Name), local: t.Name.Local}
	ns, ok := scope[t.Name.Space]
	if !ok && t.Name.Space != "" {
		return nil, fmt.Errorf("%w: undeclared prefix %q", ErrMalformed, t.Name.Space)
	}
	el.ns = ns
	seen := make(map[string]bool, len(t.Attr))
	for _, a := range t.Attr {
		name := qname(a.Name)
		if seen[name] {
			return nil, fmt.Errorf("%w: repeated attribute %q", ErrMalformed, name)
		}
		seen[name] = true
		at := xattr{name: name, local: a.Name.Local, value: a.Value}
		switch {
		case a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns"):
			at.ns = nsXMLNS
		case a.Name.Space == "":
			at.ns = ""
		default:
			uri, ok := scope[a.Name.Space]
			if !ok {
				return nil, fmt.Errorf("%w: undeclared prefix %q", ErrMalformed, a.Name.Space)
			}
			at.ns = uri
		}
		el.attrs = append(el.attrs, at)
	}
	return el, nil
}

// addXNode appends n to the innermost open element.
func addXNode(stack []*xnode, n *xnode) {
	parent := stack[len(stack)-1]
	parent.kids = append(parent.kids, n)
}

// hasXElement reports whether n has an element child, which the root must have.
func hasXElement(n *xnode) bool {
	for _, c := range n.kids {
		if c.kind == xElem {
			return true
		}
	}
	return false
}

// serializeXML writes the tree back to bytes. Names and attribute order are the
// ones parsed; text is escaped, so the text a parser reads is unchanged.
func serializeXML(root *xnode) []byte {
	var buf bytes.Buffer
	for _, c := range root.kids {
		c.write(&buf)
	}
	return buf.Bytes()
}

// write appends the markup of n to buf.
func (n *xnode) write(buf *bytes.Buffer) {
	switch n.kind {
	case xElem:
		buf.WriteByte('<')
		buf.WriteString(n.name)
		for _, a := range n.attrs {
			buf.WriteByte(' ')
			buf.WriteString(a.name)
			buf.WriteString(`="`)
			xmlEscape(buf, a.value, true)
			buf.WriteByte('"')
		}
		// An empty text node is no content: a node left with one is written as an
		// empty element, so a second clean writes the same bytes.
		if !hasContentKid(n.kids) {
			buf.WriteString("/>")
			return
		}
		buf.WriteByte('>')
		for _, c := range n.kids {
			c.write(buf)
		}
		buf.WriteString("</")
		buf.WriteString(n.name)
		buf.WriteByte('>')
	case xText:
		xmlEscape(buf, n.text, false)
	case xComment:
		buf.WriteString("<!--")
		buf.WriteString(n.text)
		buf.WriteString("-->")
	case xPI:
		buf.WriteString("<?")
		buf.WriteString(n.name)
		if n.text != "" {
			buf.WriteByte(' ')
			buf.WriteString(n.text)
		}
		buf.WriteString("?>")
	case xDirective:
		buf.WriteString("<!")
		buf.WriteString(n.text)
		buf.WriteByte('>')
	}
}

// xmlEscape escapes text for element content, or for an attribute value when
// attr is true. Carriage returns and, in attributes, tabs and newlines are
// written as character references so that parsers keep them.
func xmlEscape(buf *bytes.Buffer, s string, attr bool) {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			buf.WriteString("&amp;")
		case '<':
			buf.WriteString("&lt;")
		case '>':
			buf.WriteString("&gt;")
		case '"':
			if attr {
				buf.WriteString("&quot;")
			} else {
				buf.WriteByte(c)
			}
		case '\r':
			buf.WriteString("&#xD;")
		case '\t', '\n':
			if attr {
				fmt.Fprintf(buf, "&#x%X;", c)
			} else {
				buf.WriteByte(c)
			}
		default:
			buf.WriteByte(c)
		}
	}
}

// is reports whether n is an element with the given namespace and local name.
func (n *xnode) is(ns, local string) bool {
	return n.kind == xElem && n.ns == ns && n.local == local
}

// attrVal returns the value of the attribute with the given namespace and local
// name, and whether it exists.
func (n *xnode) attrVal(ns, local string) (string, bool) {
	for _, a := range n.attrs {
		if a.ns == ns && a.local == local {
			return a.value, true
		}
	}
	return "", false
}

// setAttrValue sets the value of an existing attribute. It does nothing when
// the attribute is absent, so the caller's check decides what is reported.
func (n *xnode) setAttrValue(ns, local, value string) {
	for i := range n.attrs {
		if n.attrs[i].ns == ns && n.attrs[i].local == local {
			n.attrs[i].value = value
		}
	}
}

// setOrAddAttr sets an attribute in ns, adding it when it is absent. The added
// attribute takes the element's own prefix, which is bound to ns in the file.
func (n *xnode) setOrAddAttr(ns, local, value string) {
	for i := range n.attrs {
		if n.attrs[i].ns == ns && n.attrs[i].local == local {
			n.attrs[i].value = value
			return
		}
	}
	prefix, _, ok := strings.Cut(n.name, ":")
	if !ok {
		return
	}
	n.attrs = append(n.attrs, xattr{name: prefix + ":" + local, ns: ns, local: local, value: value})
}

// child returns the first element child with the given namespace and name, or nil.
func (n *xnode) child(ns, local string) *xnode {
	for _, c := range n.kids {
		if c.is(ns, local) {
			return c
		}
	}
	return nil
}

// textContent returns the text below n, in document order.
func (n *xnode) textContent() string {
	var b strings.Builder
	var walk func(*xnode)
	walk = func(x *xnode) {
		if x.kind == xText {
			b.WriteString(x.text)
		}
		for _, c := range x.kids {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// setText replaces the content of n with one text node.
func (n *xnode) setText(s string) {
	n.kids = []*xnode{{kind: xText, text: s}}
}

// prune removes every descendant of n for which drop returns true. drop is
// called once per node, before its children; a dropped node's children are not
// visited. The recursion depth is bounded by the parser's nesting limit.
func (n *xnode) prune(drop func(c *xnode) bool) {
	out := n.kids[:0]
	for _, c := range n.kids {
		if drop(c) {
			continue
		}
		c.prune(drop)
		out = append(out, c)
	}
	n.kids = out
}

// docElement returns the root element of a parsed document.
func (n *xnode) docElement() *xnode {
	for _, c := range n.kids {
		if c.kind == xElem {
			return c
		}
	}
	return nil
}

// eachElem calls fn for every element in the tree below n, in document order.
func (n *xnode) eachElem(fn func(e *xnode)) {
	for _, c := range n.kids {
		if c.kind == xElem {
			fn(c)
			c.eachElem(fn)
		}
	}
}

// dropAttrs removes the attributes for which drop returns true from e, calling
// report for each one removed.
func (e *xnode) dropAttrs(drop func(a xattr) bool, report func(a xattr)) {
	out := e.attrs[:0]
	for _, a := range e.attrs {
		if drop(a) {
			report(a)
			continue
		}
		out = append(out, a)
	}
	e.attrs = out
}

// xmlDeclOnly reports whether a processing instruction is the XML declaration,
// which is the only one a cleaned part keeps.
func xmlDeclOnly(n *xnode) bool {
	return n.kind == xPI && n.name == "xml"
}

// commonXMLClean removes what no part of an OpenDocument or EPUB file needs:
// comments, processing instructions other than the XML declaration (they can
// name external stylesheets or programs), and DOCTYPE declarations. The
// callers report the counts under the part name.
func commonXMLClean(j *job, part string, root *xnode) {
	root.prune(func(c *xnode) bool {
		switch {
		case c.kind == xComment:
			j.remove(KindComment, part+": XML comment", 1)
			return true
		case c.kind == xPI && !xmlDeclOnly(c):
			j.remove(KindStructure, part+": processing instruction "+c.name, 1)
			return true
		case c.kind == xDirective:
			j.remove(KindStructure, part+": DOCTYPE declaration", 1)
			return true
		}
		return false
	})
}

// setAttrFunc replaces the value of each attribute of e that matches ns and
// local for which fn returns ok, and leaves the others alone.
func (n *xnode) setAttrFunc(ns, local string, fn func(v string) (string, bool)) {
	for i := range n.attrs {
		if n.attrs[i].ns != ns || n.attrs[i].local != local {
			continue
		}
		if nv, ok := fn(n.attrs[i].value); ok {
			n.attrs[i].value = nv
		}
	}
}

// hasContentKid reports whether any child is more than an empty text node.
func hasContentKid(kids []*xnode) bool {
	for _, c := range kids {
		if c.kind == xText && c.text == "" {
			continue
		}
		return true
	}
	return false
}
