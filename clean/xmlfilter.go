package clean

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// ooxmlMaxDepth bounds element nesting in one XML part. Office markup nests about
// twenty levels; 200 leaves room for odd but valid files and stops deep nesting.
const ooxmlMaxDepth = 200

// xmlNS is the namespace URI of the reserved prefix xml.
const xmlNS = "http://www.w3.org/XML/1998/namespace"

// xmlNode is one element or text run of a parsed XML part. Comments and
// processing instructions are not kept: the parser counts them and the caller
// reports them. Element and attribute names keep their original prefix, so a
// markup-compatibility attribute such as mc:Ignorable="w14 w15" still names
// prefixes that are declared in the output.
type xmlNode struct {
	text   string // character data when kind is xmlText
	kind   xmlKind
	space  string // resolved namespace URI of an element
	prefix string // prefix as written, "" for the default namespace
	local  string
	attrs  []xmlAttr
	kids   []*xmlNode
}

type xmlKind uint8

const (
	xmlElem xmlKind = iota
	xmlText
)

// xmlAttr is one attribute. A namespace declaration is an attribute too: its
// prefix is "xmlns" (local is the bound prefix) or it has no prefix and the
// local name "xmlns" for the default namespace. Both are kept as written.
type xmlAttr struct {
	space  string // resolved namespace URI, "" for unprefixed attributes
	prefix string
	local  string
	value  string
}

// xmlStats counts what the parser dropped, so the caller can report it.
type xmlStats struct {
	comments int
	procs    int
}

// xmlEdit tells editTree what to do with an element.
type xmlEdit uint8

const (
	xmlKeep   xmlEdit = iota
	xmlDrop           // remove the element and everything inside it
	xmlUnwrap         // remove the start and end tags, keep the content
)

// parseXMLSafe parses one XML part into a tree. It refuses what could hide
// data or exhaust memory: document type declarations (so no entity
// declarations and no external entities), encodings other than UTF-8, nesting
// deeper than ooxmlMaxDepth, and more than maxNodes elements and text runs. Only
// the predefined entities and character references are accepted.
func parseXMLSafe(data []byte, maxNodes int) (*xmlNode, xmlStats, error) {
	var st xmlStats
	if len(data) >= 2 && ((data[0] == 0xFE && data[1] == 0xFF) || (data[0] == 0xFF && data[1] == 0xFE) || data[0] == 0 || data[1] == 0) {
		return nil, st, fmt.Errorf("%w: XML is not UTF-8", ErrUnsupported)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true

	type open struct {
		raw   string
		marks int // namespace bindings this element added
		node  *xmlNode
	}
	var (
		stack  []open
		nsDecl []xmlNSBinding
		root   *xmlNode
		cur    *xmlNode // innermost open element, nil outside the root
		nodes  int
		closed bool
	)
	resolve := func(prefix string) (string, bool) {
		if prefix == "xml" {
			return xmlNS, true
		}
		for i := len(nsDecl) - 1; i >= 0; i-- {
			if nsDecl[i].prefix == prefix {
				return nsDecl[i].uri, true
			}
		}
		return "", prefix == "" // no default namespace is fine; an unbound prefix is not
	}
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, st, fmt.Errorf("%w: XML syntax: %v", ErrMalformed, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if closed {
				return nil, st, fmt.Errorf("%w: content after the root element", ErrMalformed)
			}
			if len(stack)+1 > ooxmlMaxDepth {
				return nil, st, fmt.Errorf("%w: XML nests deeper than %d", ErrLimit, ooxmlMaxDepth)
			}
			nodes++
			if nodes > maxNodes {
				return nil, st, fmt.Errorf("%w: XML part has more than %d elements", ErrLimit, maxNodes)
			}
			// Declarations on this element apply to its own name and attributes,
			// so they are bound before anything is resolved.
			marks := 0
			n := &xmlNode{kind: xmlElem, prefix: t.Name.Space, local: t.Name.Local}
			for _, a := range t.Attr {
				switch {
				case a.Name.Space == "xmlns":
					nsDecl = append(nsDecl, xmlNSBinding{prefix: a.Name.Local, uri: a.Value})
					marks++
				case a.Name.Space == "" && a.Name.Local == "xmlns":
					nsDecl = append(nsDecl, xmlNSBinding{prefix: "", uri: a.Value})
					marks++
				}
			}
			for _, a := range t.Attr {
				xa := xmlAttr{prefix: a.Name.Space, local: a.Name.Local, value: a.Value}
				if a.Name.Space != "" && a.Name.Space != "xmlns" {
					uri, ok := resolve(a.Name.Space)
					if !ok {
						return nil, st, fmt.Errorf("%w: unbound prefix %q", ErrMalformed, a.Name.Space)
					}
					xa.space = uri
				}
				n.attrs = append(n.attrs, xa)
			}
			uri, ok := resolve(t.Name.Space)
			if !ok {
				return nil, st, fmt.Errorf("%w: unbound prefix %q", ErrMalformed, t.Name.Space)
			}
			n.space = uri
			if root == nil {
				root = n
			} else {
				cur.kids = append(cur.kids, n)
			}
			cur = n
			raw := t.Name.Local
			if t.Name.Space != "" {
				raw = t.Name.Space + ":" + t.Name.Local
			}
			stack = append(stack, open{raw: raw, marks: marks, node: n})
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, st, fmt.Errorf("%w: unexpected end tag", ErrMalformed)
			}
			top := stack[len(stack)-1]
			raw := t.Name.Local
			if t.Name.Space != "" {
				raw = t.Name.Space + ":" + t.Name.Local
			}
			if raw != top.raw {
				return nil, st, fmt.Errorf("%w: end tag %q does not match %q", ErrMalformed, raw, top.raw)
			}
			stack = stack[:len(stack)-1]
			nsDecl = nsDecl[:len(nsDecl)-top.marks]
			if len(stack) == 0 {
				closed = true
				cur = nil
			} else {
				cur = stack[len(stack)-1].node
			}
		case xml.CharData:
			if len(stack) == 0 {
				if len(bytes.TrimSpace(t)) != 0 {
					return nil, st, fmt.Errorf("%w: text outside the root element", ErrMalformed)
				}
				continue
			}
			nodes++
			if nodes > maxNodes {
				return nil, st, fmt.Errorf("%w: XML part has more than %d nodes", ErrLimit, maxNodes)
			}
			cur.kids = append(cur.kids, &xmlNode{kind: xmlText, text: string(t)})
		case xml.Comment:
			st.comments++
		case xml.ProcInst:
			if t.Target != "xml" {
				st.procs++
			}
		case xml.Directive:
			return nil, st, fmt.Errorf("%w: XML document type declaration", ErrUnsupported)
		}
	}
	if root == nil || !closed {
		return nil, st, fmt.Errorf("%w: XML has no complete root element", ErrMalformed)
	}
	return root, st, nil
}

// xmlNSBinding is one namespace prefix in scope while parsing.
type xmlNSBinding struct {
	prefix, uri string
}

// is reports whether n is an element with this namespace URI and local name.
func (n *xmlNode) is(space, local string) bool {
	return n.kind == xmlElem && n.space == space && n.local == local
}

// attr returns the value of the attribute with this namespace URI and local
// name, and whether it is present.
func (n *xmlNode) attr(space, local string) (string, bool) {
	for _, a := range n.attrs {
		if a.local == local && a.space == space && a.prefix != "xmlns" {
			return a.value, true
		}
	}
	return "", false
}

// setAttr sets an existing attribute, or does nothing when it is absent.
func (n *xmlNode) setAttr(space, local, value string) {
	for i := range n.attrs {
		a := &n.attrs[i]
		if a.local == local && a.space == space && a.prefix != "xmlns" {
			a.value = value
			return
		}
	}
}

// delAttr removes every attribute with this namespace URI and local name and
// returns how many were removed.
func (n *xmlNode) delAttr(space, local string) int {
	out := n.attrs[:0]
	removed := 0
	for _, a := range n.attrs {
		if a.local == local && a.space == space && a.prefix != "xmlns" {
			removed++
			continue
		}
		out = append(out, a)
	}
	n.attrs = out
	return removed
}

// editTree walks the element tree in document order. fn decides what happens to
// each element before its children are visited: keep it, drop it with its
// content, or unwrap it (its children take its place). Text is never changed.
func editTree(n *xmlNode, fn func(*xmlNode) xmlEdit) {
	var out []*xmlNode
	for _, k := range n.kids {
		if k.kind != xmlElem {
			out = append(out, k)
			continue
		}
		switch fn(k) {
		case xmlDrop:
			continue
		case xmlUnwrap:
			editTree(k, fn)
			out = append(out, k.kids...)
		default:
			editTree(k, fn)
			out = append(out, k)
		}
	}
	n.kids = out
}

// marshalXML writes the tree with a standard UTF-8 declaration. Attribute and
// text values are escaped; prefixes and declarations are written as parsed.
func marshalXML(root *xmlNode) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	writeXMLNode(&b, root)
	return b.Bytes()
}

func writeXMLNode(b *bytes.Buffer, n *xmlNode) {
	if n.kind == xmlText {
		_ = xml.EscapeText(b, []byte(n.text))
		return
	}
	name := joinName(n.prefix, n.local)
	b.WriteByte('<')
	b.WriteString(name)
	for _, a := range n.attrs {
		b.WriteByte(' ')
		b.WriteString(joinName(a.prefix, a.local))
		b.WriteString(`="`)
		_ = xml.EscapeText(b, []byte(a.value))
		b.WriteByte('"')
	}
	if len(n.kids) == 0 {
		b.WriteString("/>")
		return
	}
	b.WriteByte('>')
	for _, k := range n.kids {
		writeXMLNode(b, k)
	}
	b.WriteString("</")
	b.WriteString(name)
	b.WriteByte('>')
}

func joinName(prefix, local string) string {
	if prefix == "" {
		return local
	}
	return prefix + ":" + local
}

// textContent returns the concatenated character data below n.
func (n *xmlNode) textContent() string {
	var b strings.Builder
	var walk func(*xmlNode)
	walk = func(p *xmlNode) {
		if p.kind == xmlText {
			b.WriteString(p.text)
			return
		}
		for _, k := range p.kids {
			walk(k)
		}
	}
	walk(n)
	return b.String()
}

// walk calls fn for every element below n, n included, in document order.
func (n *xmlNode) walk(fn func(*xmlNode)) {
	if n.kind == xmlElem {
		fn(n)
	}
	for _, k := range n.kids {
		if k.kind == xmlElem {
			k.walk(fn)
		}
	}
}
