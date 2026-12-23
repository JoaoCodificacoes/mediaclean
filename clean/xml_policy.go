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
// is not allowed is removed but its content is kept, so the text stays. Any
// other element with a disallowed target is removed with its content. The
// report names the element, never the target, so a local path is not repeated.
func (lr linkRules) rewrite(j *job, part string, n *xnode) []*xnode {
	if n.kind != xElem {
		return []*xnode{n}
	}
	if lr.badLink(n) != "" {
		if n.local == "a" && (n.ns == nsXHTML || n.ns == nsText || n.ns == "") {
			j.remove(KindProvenance, part+": link to a local or external file removed (text kept)", 1)
			var out []*xnode
			for _, c := range n.kids {
				out = append(out, lr.rewrite(j, part, c)...)
			}
			return out
		}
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

// xmlNamespacePolicy removes elements and attributes in namespaces that are not
// in xmlAllowedNS, and the namespace declarations of such namespaces. It also
// removes data-* attributes, which carry application data. Each removal is
// reported under part.
func xmlNamespacePolicy(j *job, part string, root *xnode) {
	root.prune(func(c *xnode) bool {
		if c.kind == xElem && c.ns != "" && !xmlAllowedNS[c.ns] {
			j.remove(KindStructure, part+": element "+c.name+" in an unknown namespace", 1)
			return true
		}
		return false
	})
	root.eachElem(func(e *xnode) {
		e.dropAttrs(func(a xattr) bool {
			switch {
			case a.ns == nsXMLNS:
				return a.value != "" && !xmlAllowedNS[a.value]
			case a.ns == "":
				return strings.HasPrefix(a.local, "data-")
			case a.ns == nsXML:
				return false
			}
			return !xmlAllowedNS[a.ns]
		}, func(a xattr) {
			if a.ns == "" {
				j.remove(KindUserData, part+": data attribute "+a.name, 1)
				return
			}
			if a.ns != nsXMLNS {
				j.remove(KindStructure, part+": attribute "+a.name+" in an unknown namespace", 1)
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
