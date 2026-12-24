package clean

import (
	_ "embed"
	"strings"
	"sync"
)

// Extension markup (ext elements and mc:AlternateContent) is ignorable by
// design. Unknown extension markup is dropped, not refused, and reported. The
// table in ooxml_ext.txt lists the element names of each extension namespace
// and the decision for each ext uri, from the real files (see
// scripts/gates/ooxml_ext.py). The main body is not affected: an unknown
// element there still refuses the file in vocabularyStep.

//go:embed ooxml_ext.txt
var ooxExtText string

const nsMCExt = "http://schemas.openxmlformats.org/markup-compatibility/2006"

type ooxExtTable struct {
	names map[string]map[string]bool // extension namespace -> element names
	keep  map[string]bool            // ext uri -> keep
}

var (
	extOnce  sync.Once
	extTable ooxExtTable
)

// ooxExt parses the embedded table once.
func ooxExt() ooxExtTable {
	extOnce.Do(func() {
		extTable = ooxExtTable{names: map[string]map[string]bool{}, keep: map[string]bool{}}
		for _, line := range strings.Split(ooxExtText, "\n") {
			f := strings.Split(line, "\t")
			switch {
			case len(f) == 3 && f[0] == "N":
				set := map[string]bool{}
				for _, n := range strings.Fields(f[2]) {
					set[n] = true
				}
				extTable.names[f[1]] = set
			case len(f) >= 3 && f[0] == "U":
				extTable.keep[f[1]] = f[2] == "keep"
			}
		}
	})
	return extTable
}

// ooxExtNameKept reports whether an element is known inside its extension
// namespace (or a core namespace, where the element list decides).
func ooxExtNameKept(space, local string) bool {
	if ooxKnownNS[space] {
		return ooxElementListed(local)
	}
	set, ok := ooxExt().names[space]
	return ok && set[local]
}

// ooxHasUnknown reports whether an element or any descendant is unknown: in a
// core namespace with an unlisted name, or in a namespace the extension table
// covers with a name it does not list. A namespace the table does not cover at
// all is not judged here, so its markup is left as it is.
func ooxHasUnknown(n *xmlNode) bool {
	for _, k := range n.kids {
		if k.kind != xmlElem {
			continue
		}
		if k.space != nsMCExt && (ooxKnownNS[k.space] || ooxExt().names[k.space] != nil) && !ooxExtNameKept(k.space, k.local) {
			return true
		}
		if ooxHasUnknown(k) {
			return true
		}
	}
	return false
}

// extensionStep drops ignorable markup that the tables do not list.
func extensionStep(root *xmlNode, t *ooxTally) error {
	ooxExtWalk(root, ooxDeclaredPrefixes(root), t)
	return nil
}

// ooxExtWalk visits the children of n. An ext element is an extension only
// inside an extLst: in DrawingML a:ext is also a shape size under a:xfrm.
func ooxExtWalk(n *xmlNode, known map[string]bool, t *ooxTally) {
	var out []*xmlNode
	for _, k := range n.kids {
		if k.kind != xmlElem {
			out = append(out, k)
			continue
		}
		inExtList := n.local == "extLst" && ooxKnownNS[n.space]
		switch ooxExtEdit(k, inExtList, known, t) {
		case xmlDrop:
			continue
		case xmlUnwrap:
			ooxExtWalk(k, known, t)
			out = append(out, k.kids...)
		default:
			ooxExtWalk(k, known, t)
			out = append(out, k)
		}
	}
	n.kids = out
}

// ooxExtEdit decides one element. It replaces an AlternateContent whose Choice
// has unknown markup with its Fallback, drops an ext whose uri is not kept or
// that holds unknown markup, and drops an unknown element of an extension
// namespace.
func ooxExtEdit(e *xmlNode, inExtList bool, known map[string]bool, t *ooxTally) xmlEdit {
	if e.space == nsMCExt && e.local == "AlternateContent" {
		var choice, fallback *xmlNode
		for _, k := range e.kids {
			if k.kind != xmlElem || k.space != nsMCExt {
				continue
			}
			switch k.local {
			case "Choice":
				if choice == nil {
					choice = k
				}
			case "Fallback":
				if fallback == nil {
					fallback = k
				}
			}
		}
		if choice == nil || !ooxHasUnknown(choice) && ooxRequiresKnown(choice, known) {
			return xmlKeep
		}
		t.add(true, KindUnknownBlock, "mc:AlternateContent choice with unknown markup replaced by its fallback", 1)
		if fallback == nil {
			return xmlDrop
		}
		e.kids = fallback.kids
		return xmlUnwrap
	}
	if inExtList && e.local == "ext" {
		uri, _ := e.attr("", "uri")
		if !ooxExt().keep[uri] || ooxHasUnknown(e) {
			t.add(true, KindUnknownBlock, "extension dropped (not kept by the table): "+uri, 1)
			return xmlDrop
		}
		return xmlKeep
	}
	if e.space != "" && !ooxKnownNS[e.space] && e.space != nsMCExt {
		if _, ok := ooxExt().names[e.space]; ok && !ooxExtNameKept(e.space, e.local) {
			t.add(true, KindUnknownBlock, "unknown element in an extension namespace: "+e.local, 1)
			return xmlDrop
		}
	}
	return xmlKeep
}

// ooxRequiresKnown reports whether every prefix that an mc:Choice requires is a
// prefix the part declares for a namespace the cleaner knows.
func ooxRequiresKnown(choice *xmlNode, known map[string]bool) bool {
	req, ok := choice.attr("", "Requires")
	if !ok || req == "" {
		return false // a choice without a requirement is not one the cleaner can judge
	}
	for _, p := range strings.Fields(req) {
		if !known[p] {
			return false
		}
	}
	return true
}
