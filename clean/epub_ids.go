package clean

import (
	"strconv"
	"strings"
)

// An identifier in an EPUB (an id attribute in a content document, in the
// package document or in the navigation file) is read by no reader, and the
// references to it (fragment links, refines, spine references) say only which
// element they point at. Each one is replaced by a generated identifier that
// every reference follows. A reference to an identifier that is not in the
// package is removed, so its text does not stay in the book. Manifest item
// identifiers are renamed by epubRenameManifestIDs, which runs after this map.

// epubIDPrefix starts the generated identifiers of content and package elements.
const epubIDPrefix = "x"

// isGeneratedID reports whether an identifier has the generated form, so a second
// clean keeps it as it is.
func isGeneratedID(v string) bool {
	return len(v) > len(epubIDPrefix) && strings.HasPrefix(v, epubIDPrefix) && alldigits(v[len(epubIDPrefix):])
}

// epubManifestIDs returns the identifiers of the manifest items.
func epubManifestIDs(pkg *xnode) map[string]bool {
	out := map[string]bool{}
	man := pkg.child(nsOPF, "manifest")
	if man == nil {
		return out
	}
	for _, e := range man.kids {
		if !e.is(nsOPF, "item") {
			continue
		}
		if v, ok := e.attrVal("", "id"); ok {
			out[v] = true
		}
	}
	return out
}

// epubIDAttr reports whether an attribute holds an identifier.
func epubIDAttr(a xattr) bool {
	return (a.ns == "" || a.ns == nsXML) && a.local == "id"
}

// epubCollectIDs maps every identifier in the package document (outside the
// manifest) and in the content documents that are kept to a generated one. The
// members are read in archive order, so the mapping is the same for the same
// input.
func epubCollectIDs(j *job, mem []zipMember, role map[string]string, pkg *xnode) map[string]string {
	manIDs := epubManifestIDs(pkg)
	var order []string
	seen := map[string]bool{}
	add := func(v string) {
		if v == "" || seen[v] || manIDs[v] {
			return
		}
		seen[v] = true
		order = append(order, v)
	}
	collect := func(e *xnode) {
		for _, a := range e.attrs {
			if epubIDAttr(a) {
				add(a.value)
			}
		}
	}
	collect(pkg)
	pkg.eachElem(func(e *xnode) {
		if !e.is(nsOPF, "item") {
			collect(e)
		}
	})
	for _, m := range mem {
		mt, listed := role[m.name]
		if !listed || !epubIsXMLType(mt) {
			continue
		}
		// The collector reads each member once more than the cleaning pass does, on a
		// job of its own, so the decompression limit counts the archive only once.
		scratch := newJob(j.ctx, j.opts, j.format)
		plain, err := epubInflate(scratch, m)
		if err != nil || plain == nil {
			continue
		}
		root, err := parseXML(scratch, plain)
		if err != nil {
			continue
		}
		// A content document has its own identifier space, so an identifier
		// that equals a manifest id is still renamed and its fragments follow it.
		root.eachElem(func(e *xnode) {
			for _, a := range e.attrs {
				if epubIDAttr(a) && a.value != "" && !seen[a.value] {
					seen[a.value] = true
					order = append(order, a.value)
				}
			}
		})
	}
	ids := map[string]string{}
	used := map[string]bool{}
	for v := range seen {
		used[v] = true
	}
	for v := range manIDs {
		used[v] = true
	}
	next := 0
	for _, v := range order {
		if isGeneratedID(v) {
			continue
		}
		for {
			next++
			if !used[epubIDPrefix+strconv.Itoa(next)] {
				break
			}
		}
		ids[v] = epubIDPrefix + strconv.Itoa(next)
	}
	return ids
}

// Kinds of change a reference can take.
const (
	refKept = iota
	refRenamed
	refFragmentDropped
	refDropped
)

// epubRenameIDs applies the identifier mapping to one document: its id attributes
// and the fragment references that point at them. A reference to an identifier
// that is not mapped loses its fragment, or is removed when nothing else is left.
// The package document also drops a spine entry or a refines reference that names
// nothing, and a spine toc that is not a manifest item.
func epubRenameIDs(j *job, name string, root *xnode, ids map[string]string, manIDs map[string]bool) {
	var renamed, fragDropped, dropped int
	root.eachElem(func(e *xnode) {
		for i := range e.attrs {
			a := &e.attrs[i]
			switch {
			case epubIDAttr(*a) && manIDs != nil && e.is(nsOPF, "item"):
				// A manifest item's id is renamed with the spine and manifest references.
			case epubIDAttr(*a):
				if nv, ok := ids[a.value]; ok && nv != a.value {
					a.value = nv
					renamed++
				}
			case a.ns == "" && epubIDRefAttrs[a.local]:
				if v, changedIDs, ok := epubIDList(a.value, ids); ok {
					if v != a.value {
						a.value = v
						renamed += changedIDs
					}
				} else {
					a.value = ""
					dropped++
				}
			case a.local == "href" || a.local == "src":
				nv, kind := epubFragment(a.value, ids)
				switch kind {
				case refRenamed:
					renamed++
				case refFragmentDropped:
					fragDropped++
				case refDropped:
					dropped++
				}
				a.value = nv
			case a.local == "unique-identifier" && e.is(nsOPF, "package"):
				if nv, ok := ids[a.value]; ok {
					a.value = nv
					renamed++
				}
			case a.local == "refines" && e.is(nsOPF, "meta"):
				frag := strings.TrimPrefix(a.value, "#")
				if nv, ok := ids[frag]; ok {
					if nv != frag {
						a.value = "#" + nv
						renamed++
					}
				} else if !manIDs[frag] {
					a.value = ""
					dropped++
				}
			}
		}
		e.dropAttrs(func(a xattr) bool {
			return a.value == "" && (a.local == "href" || a.local == "src" || a.local == "refines" || epubIDRefAttrs[a.local])
		}, func(xattr) {})
	})
	if renamed > 0 {
		j.remove(KindStructure, name+": identifiers replaced with generated ones", renamed)
	}
	if fragDropped > 0 {
		j.remove(KindStructure, name+": fragments naming no identifier removed", fragDropped)
	}
	if dropped > 0 {
		j.remove(KindStructure, name+": references to unknown identifiers removed", dropped)
	}
}

// epubFragment rewrites the fragment of a reference to a package identifier. It
// returns the new value and what changed. A reference to another site, or
// without a fragment, is kept as it is.
func epubFragment(v string, ids map[string]string) (string, int) {
	if strings.Contains(v, "://") || strings.HasPrefix(v, "mailto:") {
		return v, refKept
	}
	i := strings.IndexByte(v, '#')
	if i < 0 {
		return v, refKept
	}
	base, frag := v[:i], v[i+1:]
	if frag == "" {
		return v, refKept
	}
	if nv, ok := ids[frag]; ok {
		if nv == frag {
			return v, refKept
		}
		return base + "#" + nv, refRenamed
	}
	if isGeneratedID(frag) {
		return v, refKept
	}
	if base == "" {
		return "", refDropped
	}
	return base, refFragmentDropped
}

// epubPruneSpine removes the spine entries that name no manifest item, and the
// spine toc that names none.
func epubPruneSpine(j *job, name string, pkg *xnode, manIDs map[string]bool) {
	spine := pkg.child(nsOPF, "spine")
	if spine == nil {
		return
	}
	if v, ok := spine.attrVal("", "toc"); ok && !manIDs[v] {
		spine.dropAttrs(func(a xattr) bool { return a.local == "toc" && a.ns == "" }, func(xattr) {
			j.remove(KindStructure, name+": spine toc naming no manifest item removed", 1)
		})
	}
	spine.prune(func(c *xnode) bool {
		if !c.is(nsOPF, "itemref") {
			return false
		}
		v, _ := c.attrVal("", "idref")
		if manIDs[v] {
			return false
		}
		j.remove(KindStructure, name+": spine entry naming no manifest item removed", 1)
		return true
	})
}

// epubIDList maps each identifier of a space-separated list through ids. Names the
// mapping does not hold are dropped. It returns the new list, the number of names
// renamed, and false when no name is left.
func epubIDList(v string, ids map[string]string) (string, int, bool) {
	var out []string
	renamed := 0
	for _, w := range strings.Fields(v) {
		nv, ok := ids[w]
		if !ok {
			if isGeneratedID(w) {
				out = append(out, w)
			}
			continue
		}
		if nv != w {
			renamed++
		}
		out = append(out, nv)
	}
	if len(out) == 0 {
		return "", 0, false
	}
	return strings.Join(out, " "), renamed, true
}
