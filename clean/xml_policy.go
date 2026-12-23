package clean

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// xmlAllowedNS is the set of namespaces an OpenDocument or EPUB part may use.
// Anything else (an application's private namespace, a vendor extension) is
// removed with the element or attribute that uses it, and the removal is
// reported. The OpenDocument entries are the 1.2 and 1.3 namespaces. The
// LibreOffice entries are the ones this package has reviewed: the experimental
// loext namespace and the two OpenOffice office namespaces it writes.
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
	if i := strings.IndexByte(v, ':'); i >= 0 && !strings.ContainsAny(v[:i], "/") {
		switch strings.ToLower(v[:i]) {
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
		if !ok {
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

// isLinkAttr reports whether a is an attribute that names another file.
func isLinkAttr(e *xnode, a xattr) bool {
	switch {
	case a.ns == nsXLink && a.local == "href":
		return true
	case a.ns == "" && (a.local == "href" || a.local == "src" || a.local == "data" || a.local == "poster"):
		return true
	}
	return false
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
	if n.local == "a" && (n.ns == nsXHTML || n.ns == nsText || n.ns == nsSVG || n.ns == "") {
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
		j.remove(KindProvenance, part+": element "+n.name+" pointing to a local or external file removed", 1)
		return nil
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
				return a.value != "" && !xmlAllowedNS[a.value] && !strings.Contains(used, a.local+":")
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

// cssURL matches url(...) with quoted, unquoted or empty targets.
var cssURL = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)"']*))\s*\)`)

// cssImport matches an @import rule with its target.
var cssImport = regexp.MustCompile(`(?i)@import\s+(?:url\(\s*)?(?:"([^"]*)"|'([^']*)'|([^\s;)]+))[^;]*;`)

// cssLinkPolicy removes @import rules and replaces url() values whose targets
// are not allowed by the link policy. It returns the new text and the number of
// changes. The input must already have its comments removed.
func cssLinkPolicy(j *job, part string, css []byte, lr linkRules) ([]byte, int) {
	n := 0
	target := func(m []string) string {
		for _, s := range m[1:] {
			if s != "" {
				return s
			}
		}
		return ""
	}
	out := cssImport.ReplaceAllFunc(css, func(b []byte) []byte {
		sub := cssImport.FindSubmatch(b)
		strs := make([]string, len(sub))
		for i, s := range sub {
			strs[i] = string(s)
		}
		if _, ok := linkAllowed(target(strs), lr.dir, lr.pkg); ok {
			return b
		}
		n++
		j.remove(KindProvenance, part+": CSS @import of a local or external file removed", 1)
		return nil
	})
	out = cssURL.ReplaceAllFunc(out, func(b []byte) []byte {
		sub := cssURL.FindSubmatch(b)
		strs := make([]string, len(sub))
		for i, s := range sub {
			strs[i] = string(s)
		}
		if _, ok := linkAllowed(target(strs), lr.dir, lr.pkg); ok {
			return b
		}
		n++
		j.remove(KindProvenance, part+": CSS url() of a local or external file replaced", 1)
		return []byte("url()")
	})
	return out, n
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
