package clean

import (
	"net/url"
	"path"
	"strings"
)

// xmlAllowedNS is the set of namespaces an OpenDocument or EPUB part may use.
// Anything else (an application's private namespace, a vendor extension) is
// removed with the element or attribute that uses it, and the removal is
// reported. The OpenDocument entries are the 1.2 and 1.3 namespaces. The
// LibreOffice entries are the ones this package has reviewed: the experimental
// loext namespace and the two OpenOffice office namespaces it writes.
// nsSSML is the W3C speech synthesis namespace. EPUB 3 uses its ph and alphabet
// attributes for the pronunciation of a word, which a reading system needs.
const nsSSML = "http://www.w3.org/2001/10/synthesis"

var xmlAllowedNS = map[string]bool{
	nsXML:        true,
	nsXLink:      true,
	nsOffice:     true,
	nsStyle:      true,
	nsText:       true,
	nsTable:      true,
	nsDraw:       true,
	nsPresent:    true,
	nsChart:      true,
	nsDr3d:       true,
	nsForm:       true,
	nsODFScript:  true,
	nsNumber:     true,
	nsMeta:       true,
	nsConfig:     true,
	nsAnim:       true,
	nsSMILCompat: true,
	nsSVGCompat:  true,
	nsSSML:       true,
	nsFO:         true,
	nsDB:         true,
	nsManifest:   true,
	nsDC:         true,
	nsScript:     true,
	nsLOExt:      true,
	nsCalcExt:    true,
	nsOOo2009:    true,
	nsOOo2004:    true,
	// EPUB and XHTML.
	nsXHTML:     true,
	nsSVG:       true,
	nsOPF:       true,
	nsDCTerms:   true,
	nsNCX:       true,
	nsOCF:       true,
	nsXMLEnc:    true,
	nsIDPFEmbed: true,
	nsOPS:       true,
	nsSMIL:      true,
	nsMathML:    true,
	// Chemical Markup Language, a published vocabulary whose elements hold text.
	nsCML: true,
}

// linkAllowed reports whether a link or reference value may stay in the file:
// http, https and mailto links, fragments inside the document, and paths to a
// member of the package that stay inside it. Local files (file:, UNC, absolute
// paths, drive letters), data URIs and paths that leave the package are not
// allowed.
func linkAllowed(v string, dir string, pkg map[string]bool) (string, bool) {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "#") {
		return "", true
	}
	if scheme, ok := urlScheme(v); ok {
		switch scheme {
		case "http", "https", "mailto":
			return "", true
		}
		return "", false
	}
	if strings.HasPrefix(v, "/") || strings.Contains(v, `\`) {
		return "", false
	}
	p := v
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	un, err := url.PathUnescape(p)
	if err != nil {
		return "", false
	}
	full := path.Join(dir, un)
	if full == "." || strings.HasPrefix(full, "../") || full == ".." || !pkg[full] {
		return "", false
	}
	return full, true
}

// urlScheme returns the scheme of a URL reference, lower-cased, when it has one.
// A scheme is a letter followed by letters, digits, '+', '-' or '.', and it must
// end in a ':' that comes before any '/', '?' or '#'. A colon after those, as in
// "page.xhtml#xywh=percent:0,0,100,43", is not a scheme.
func urlScheme(v string) (string, bool) {
	end := len(v)
	if i := strings.IndexAny(v, "/?#"); i >= 0 {
		end = i
	}
	i := strings.IndexByte(v[:end], ':')
	if i <= 0 {
		return "", false
	}
	for k := 0; k < i; k++ {
		c := v[k]
		letter := ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
		digit := '0' <= c && c <= '9'
		sign := c == '+' || c == '-' || c == '.'
		if k == 0 && !letter || k > 0 && !(letter || digit || sign) {
			return "", false
		}
	}
	return strings.ToLower(v[:i]), true
}

// linkRules is the link policy of one part: the directory the part lies in,
// the members of the package, and where to record the members the part refers
// to (nil when that is not needed).
type linkRules struct {
	dir  string
	pkg  map[string]bool
	refs map[string]bool
}

// badLink returns the name of the first attribute of e whose target is not
// allowed, or "" when every target is allowed. It also records the in-package
// members that e refers to.
func (lr linkRules) badLink(e *xnode) string {
	bad := ""
	for _, a := range e.attrs {
		if !isLinkAttr(e, a) {
			continue
		}
		full, ok := linkAllowed(a.value, lr.dir, lr.pkg)
		if !ok || loadsOnOpen(e, a) {
			if bad == "" {
				bad = a.name
			}
			continue
		}
		if full != "" && lr.refs != nil {
			lr.refs[full] = true
		}
	}
	return bad
}

// loadsOnOpen reports whether a names a remote (http or https) resource that the
// element fetches when the document is shown, rather than one the reader follows.
// An anchor is followed only on a click, so its remote target is kept.
func loadsOnOpen(e *xnode, a xattr) bool {
	if isAnchor(e) {
		return false
	}
	scheme, ok := urlScheme(a.value)
	return ok && (scheme == "http" || scheme == "https")
}

// isAnchor reports whether e is a hyperlink element of the namespaces the
// policy knows (XHTML a, ODF text:a, SVG a, or an unqualified a).
func isAnchor(e *xnode) bool {
	return e.local == "a" && (e.ns == nsXHTML || e.ns == nsText || e.ns == nsSVG || e.ns == "")
}

// isLinkAttr reports whether a is an attribute that names another file.
func isLinkAttr(e *xnode, a xattr) bool {
	switch {
	case a.ns == nsXLink && a.local == "href":
		return true
	case a.ns == "" && (a.local == "href" || a.local == "src" || a.local == "data" || a.local == "poster"):
		return true
	case a.ns == "" && a.local == "action" && isFormElement(e):
		return true
	}
	return false
}

// isFormElement reports whether e is a form container or control: an ODF form
// element, or an XHTML form element. Its submit target is removed, and the
// control stays.
func isFormElement(e *xnode) bool {
	return e.ns == nsForm || e.ns == nsXHTML && e.local == "form"
}

// isRefreshMeta reports whether e is an XHTML meta element that reloads or
// redirects the page (http-equiv="refresh"). It loads another page on open.
func isRefreshMeta(e *xnode) bool {
	if e.local != "meta" || (e.ns != nsXHTML && e.ns != "") {
		return false
	}
	v, ok := e.attrVal("", "http-equiv")
	return ok && strings.EqualFold(strings.TrimSpace(v), "refresh")
}

// rewrite applies the link policy below n. An anchor (a or text:a) whose target
// is not allowed keeps its element and its content, and loses the attribute that
// named the target, so the text and the structure of the part stay as they are.
// Any other element with a disallowed target is removed with its content. The
// report names the element, never the target, so a local path is not repeated.
func (lr linkRules) rewrite(j *job, part string, n *xnode) []*xnode {
	if n.kind != xElem {
		return []*xnode{n}
	}
	if isRefreshMeta(n) {
		j.remove(KindProvenance, part+": meta refresh loads another page on open, removed", 1)
		return nil
	}
	if isAnchor(n) {
		lr.badLink(n) // records the in-package members the anchor refers to
		n.dropAttrs(func(a xattr) bool {
			if !isLinkAttr(n, a) {
				return false
			}
			_, ok := linkAllowed(a.value, lr.dir, lr.pkg)
			return !ok
		}, func(a xattr) {
			j.remove(KindProvenance, part+": link to a local or external file removed (text kept)", 1)
		})
	} else if lr.badLink(n) != "" {
		if isFormElement(n) {
			// A form control keeps its place; only the target it submits to is removed.
			n.dropAttrs(func(a xattr) bool {
				if !isLinkAttr(n, a) {
					return false
				}
				_, ok := linkAllowed(a.value, lr.dir, lr.pkg)
				return !ok || loadsOnOpen(n, a)
			}, func(a xattr) {
				j.remove(KindProvenance, part+": form control "+n.name+" submit target removed", 1)
			})
		} else {
			j.remove(KindProvenance, part+": element "+n.name+" loads or points to a local or external file, removed", 1)
			return nil
		}
	}
	var kids []*xnode
	for _, c := range n.kids {
		kids = append(kids, lr.rewrite(j, part, c)...)
	}
	n.kids = kids
	return []*xnode{n}
}

// xmlLinkPolicy applies the link policy to every element of the document.
func xmlLinkPolicy(j *job, part string, root *xnode, lr linkRules) {
	var kids []*xnode
	for _, c := range root.kids {
		kids = append(kids, lr.rewrite(j, part, c)...)
	}
	root.kids = kids
}

// odfSchemaElementNames and odfSchemaAttributeNames are the names the ODF 1.2
// schema defines, by namespace (generated from the schema, see
// scripts/gates/gen_odf_names.py).
var (
	odfSchemaElementNames   = nameSets(odfSchemaElements)
	odfSchemaAttributeNames = nameSets(odfSchemaAttributes)
)

// nameSets turns the generated space-separated name lists into sets.
func nameSets(lists map[string]string) map[string]map[string]bool {
	out := make(map[string]map[string]bool, len(lists))
	for ns, list := range lists {
		set := map[string]bool{}
		for _, name := range strings.Fields(list) {
			set[name] = true
		}
		out[ns] = set
	}
	return out
}

// odfNSPrefix is the prefix of the OpenDocument namespaces. Only those are
// checked name by name against the schema; the others are checked by namespace.
const odfNSPrefix = "urn:oasis:names:tc:opendocument:xmlns:"

// odfSchemaExtras are standard OpenDocument names that the 1.2 schema table
// does not list but that real files use: a page-number field, and the
// contextual-spacing paragraph property. Removing either would change how the
// document reads, so they are kept and the removal is not made.
var odfSchemaExtras = map[string]bool{
	nsText + " page-count":          true,
	nsStyle + " contextual-spacing": true,
}

// schemaRemovesElement reports whether the ODF schema does not define the
// element e, in a namespace the schema covers.
func schemaRemovesElement(e *xnode) bool {
	if !strings.HasPrefix(e.ns, odfNSPrefix) {
		return false
	}
	if odfSchemaExtras[e.ns+" "+e.local] {
		return false
	}
	names, covered := odfSchemaElementNames[e.ns]
	return covered && !names[e.local]
}

// schemaRemovesAttr reports whether the ODF schema does not define the attribute
// a of element e. An unqualified attribute is checked only on an ODF element.
func schemaRemovesAttr(e *xnode, a xattr) bool {
	switch {
	case a.ns == "":
		if !strings.HasPrefix(e.ns, odfNSPrefix) {
			return false
		}
		names, covered := odfSchemaAttributeNames[""]
		return covered && !names[a.local] && !odfSchemaExtras[a.ns+" "+a.local]
	case strings.HasPrefix(a.ns, odfNSPrefix):
		if odfSchemaExtras[a.ns+" "+a.local] {
			return false
		}
		names, covered := odfSchemaAttributeNames[a.ns]
		return covered && !names[a.local]
	}
	return false
}

// xmlNamespacePolicy removes elements and attributes in namespaces that are not
// in xmlAllowedNS, and the namespace declarations of such namespaces. In the
// OpenDocument namespaces it also removes every element and attribute the ODF
// schema does not define. It removes data-* attributes, which carry application
// data. Each removal is reported under part.
func xmlNamespacePolicy(j *job, part string, root *xnode) {
	// A namespace declaration whose prefix is used in a value or text (an
	// OpenDocument formula such as of:=SUM(...) is one) is kept: removing it
	// would change what those values mean. Its URI names no person.
	used := usedText(root)
	root.prune(func(c *xnode) bool {
		if c.kind != xElem {
			return false
		}
		if c.ns != "" && !xmlAllowedNS[c.ns] {
			j.remove(KindStructure, part+": element "+c.name+" in an unknown namespace", 1)
			return true
		}
		if schemaRemovesElement(c) {
			j.remove(KindStructure, part+": element "+c.name+" not defined by the ODF schema", 1)
			return true
		}
		return false
	})
	root.eachElem(func(e *xnode) {
		e.dropAttrs(func(a xattr) bool {
			switch {
			case a.ns == nsXMLNS:
				return a.value != "" && !xmlAllowedNS[a.value] && !prefixUsed(used, a.local)
			case a.ns == "":
				return strings.HasPrefix(a.local, "data-") || schemaRemovesAttr(e, a)
			case a.ns == nsXML:
				return false
			}
			return !xmlAllowedNS[a.ns] || schemaRemovesAttr(e, a)
		}, func(a xattr) {
			switch {
			case a.ns == "" && strings.HasPrefix(a.local, "data-"):
				j.remove(KindUserData, part+": data attribute "+a.name, 1)
			case a.ns == "":
				j.remove(KindStructure, part+": attribute "+a.name+" not defined by the ODF schema", 1)
			case a.ns != nsXMLNS && !xmlAllowedNS[a.ns]:
				j.remove(KindStructure, part+": attribute "+a.name+" in an unknown namespace", 1)
			case a.ns != nsXMLNS:
				j.remove(KindStructure, part+": attribute "+a.name+" not defined by the ODF schema", 1)
			}
		})
	})
}

// cssLinkPolicy removes @import rules and replaces url() values whose targets
// are not allowed by the link policy. It returns the new text and the number of
// changes. The input must already have its comments removed. The CSS is scanned
// by hand: the regexp package pulls in the large unicode tables, which the Java
// build cannot compile.
func cssLinkPolicy(j *job, part string, css []byte, lr linkRules) ([]byte, int) {
	var out []byte
	n := 0
	for i := 0; i < len(css); {
		if end, target, ok := cssImportAt(css, i); ok {
			if _, allowed := linkAllowed(target, lr.dir, lr.pkg); !allowed {
				n++
				j.remove(KindProvenance, part+": CSS @import of a local or external file removed", 1)
				i = end
				continue
			}
		} else if end, target, ok := cssURLAt(css, i); ok {
			if _, allowed := linkAllowed(target, lr.dir, lr.pkg); !allowed {
				n++
				j.remove(KindProvenance, part+": CSS url() of a local or external file replaced", 1)
				out = append(out, "url()"...)
				i = end
				continue
			}
		}
		out = append(out, css[i])
		i++
	}
	return out, n
}

// cssImportAt matches "@import" (any case), whitespace, an optional "url(", a
// quoted or bare target, and everything up to the next ';'. It returns the index
// after that ';' and the target.
func cssImportAt(css []byte, i int) (int, string, bool) {
	if !hasFoldPrefix(css[i:], "@import") {
		return 0, "", false
	}
	p := i + len("@import")
	q := skipCSSSpace(css, p)
	if q == p {
		return 0, "", false
	}
	p = q
	if hasFoldPrefix(css[p:], "url(") {
		p = skipCSSSpace(css, p+len("url("))
	}
	target, p, ok := cssTargetAt(css, p, true)
	if !ok {
		return 0, "", false
	}
	semi := indexByteFrom(css, p, ';')
	if semi < 0 {
		return 0, "", false
	}
	return semi + 1, target, true
}

// cssURLAt matches url(target) (any case), with optional whitespace inside the
// parentheses, and returns the index after ')' and the target.
func cssURLAt(css []byte, i int) (int, string, bool) {
	if !hasFoldPrefix(css[i:], "url(") {
		return 0, "", false
	}
	p := skipCSSSpace(css, i+len("url("))
	target, p, ok := cssTargetAt(css, p, false)
	if !ok {
		return 0, "", false
	}
	p = skipCSSSpace(css, p)
	if p >= len(css) || css[p] != ')' {
		return 0, "", false
	}
	return p + 1, strings.TrimSpace(target), true
}

// cssTargetAt reads a quoted target at p, or a bare one. A bare target stops at
// white space, ';' or ')' for an @import, and at ')' or a quote for url().
func cssTargetAt(css []byte, p int, isImport bool) (string, int, bool) {
	if p < len(css) && (css[p] == '"' || css[p] == '\'') {
		q := indexByteFrom(css, p+1, css[p])
		if q < 0 {
			return "", 0, false
		}
		return string(css[p+1 : q]), q + 1, true
	}
	e := p
	for e < len(css) && css[e] != ')' && css[e] != '"' && css[e] != '\'' {
		if isImport && (isCSSSpace(css[e]) || css[e] == ';') {
			break
		}
		e++
	}
	if e == p && isImport {
		return "", 0, false
	}
	return string(css[p:e]), e, true
}

// hasFoldPrefix reports whether b starts with the ASCII string s, ignoring case.
func hasFoldPrefix(b []byte, s string) bool {
	if len(b) < len(s) {
		return false
	}
	for k := 0; k < len(s); k++ {
		c := b[k]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != s[k] {
			return false
		}
	}
	return true
}

// skipCSSSpace returns the index of the first byte at or after p that is not
// white space.
func skipCSSSpace(css []byte, p int) int {
	for p < len(css) && isCSSSpace(css[p]) {
		p++
	}
	return p
}

// indexByteFrom returns the index of c in b at or after from, or -1.
func indexByteFrom(b []byte, from int, c byte) int {
	for k := from; k < len(b); k++ {
		if b[k] == c {
			return k
		}
	}
	return -1
}

// usedText returns the attribute values and text of the tree, joined, so that
// a prefix used in a value can be found.
func usedText(root *xnode) string {
	var b strings.Builder
	var walk func(*xnode)
	walk = func(n *xnode) {
		if n.kind == xText {
			b.WriteString(n.text)
			b.WriteByte(' ')
		}
		for _, a := range n.attrs {
			b.WriteString(a.value)
			b.WriteByte(' ')
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	walk(root)
	return b.String()
}

// prefixUsed reports whether a namespace prefix is written in the text: as a
// whole name followed by a colon, such as of:=SUM(...). A longer name that ends
// in the same letters (q: inside "Q:" or "faq:") does not count.
func prefixUsed(text, prefix string) bool {
	want := prefix + ":"
	for i := 0; ; {
		k := strings.Index(text[i:], want)
		if k < 0 {
			return false
		}
		at := i + k
		if at == 0 || !isNameByte(text[at-1]) {
			return true
		}
		i = at + len(want)
	}
}

// isNameByte reports whether b can be part of an XML name.
func isNameByte(b byte) bool {
	return b == '_' || b == '-' || b == '.' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}
