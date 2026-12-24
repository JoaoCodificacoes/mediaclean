package clean

import (
	"path"
	"strings"
)

// odfNameAttrs are the attributes that define a name (a style, bookmark,
// field, sequence or variable) or refer to one by that name. The reader never
// sees these names, so each one is replaced by a generated name. The same
// original name always gets the same generated name, so every reference still
// resolves. Font names and configuration names are not in this set: a font name
// is needed to choose the font, and the settings cleaner checks configuration
// names itself.
var odfNameAttrs = map[string]bool{
	nsStyle + "|name": true, nsStyle + "|parent-style-name": true, nsStyle + "|next-style-name": true,
	nsStyle + "|master-page-name": true, nsStyle + "|page-layout-name": true,
	nsStyle + "|data-style-name": true, nsStyle + "|apply-style-name": true,
	nsText + "|style-name": true, nsText + "|name": true, nsText + "|ref-name": true,
	nsTable + "|style-name": true, nsTable + "|default-cell-style-name": true,
	nsDraw + "|style-name": true, nsDraw + "|master-page-name": true,
	nsDraw + "|marker-start": true, nsDraw + "|marker-end": true,
	nsPresent + "|style-name": true, nsPresent + "|presentation-page-layout-name": true,
	nsDraw + "|layer": true, nsDraw + "|text-style-name": true,
	nsStyle + "|list-style-name": true, nsXML + "|id": true,
	nsPresent + "|name": true, nsPresent + "|use-date-time-name": true,
	nsDraw + "|fill-gradient-name": true, nsDraw + "|fill-hatch-name": true,
	nsDraw + "|fill-image-name": true, nsDraw + "|stroke-dash": true,
}

// odfNamedDrawElements are the drawing elements whose name is hidden: layers,
// markers, pages, gradients, hatches and fill images.
var odfNamedDrawElements = map[string]bool{
	"layer": true, "marker": true, "page": true, "gradient": true, "hatch": true, "fill-image": true,
	"stroke-dash": true,
}

// odfBookmarkElements are the elements whose name is a bookmark. A link to a
// fragment ("#name") is renamed only when the fragment names one of them, so a
// link to a shape, which keeps its own name, is left alone.
var odfBookmarkElements = map[string]bool{
	"bookmark": true, "bookmark-start": true, "bookmark-end": true,
	"reference-mark": true, "reference-mark-start": true, "reference-mark-end": true,
}

// odfNameFamily reports whether attribute a of element e is a name in the set
// above.
func odfNameFamily(e *xnode, a xattr) bool {
	switch {
	case a.ns == nsDraw && a.local == "name":
		return odfNamedDrawElements[e.local]
	case a.ns == nsStyle && a.local == "name" && e.local == "font-face":
		return false
	}
	return odfNameAttrs[a.ns+"|"+a.local]
}

// odfBuiltinExtra are the built-in names the templates do not show: the ones the
// application writes in documents it creates without a template.
var odfBuiltinExtra = map[string]bool{
	"Standard": true, "Table": true, "Text": true, "Drawing": true, "Figure": true,
	"Illustration": true, "Frame": true, "Graphics": true, "Caption": true, "Heading": true,
	"Title": true, "Subtitle": true, "Header": true, "Footer": true, "Footnote": true,
	"Endnote": true, "Index": true, "Marginalia": true, "Quotations": true, "Sender": true,
	"Default": true, "Default Style": true, "Default Paragraph Style": true, "standard": true,
	"layout": true, "controls": true, "background": true, "backgroundobjects": true, "notes": true,
}

// builtinName reports whether name is one of the application's own names.
func builtinName(name string) bool {
	return odfBuiltinNames[name] || odfBuiltinExtra[name] || strings.Contains(name, "_20_") ||
		strings.HasPrefix(name, "Default-")
}

// generatedName reports whether name has the form the cleaner gives its names:
// n followed by digits. Such a name is already generated and is kept as it is,
// so cleaning a file twice changes nothing the second time.
func generatedName(name string) bool {
	return len(name) > 1 && name[0] == 'n' && alldigits(name[1:])
}

// odfCollectNames builds the replacement for every name in the parts, and the set
// of bookmark names. Names are numbered in document order, skipping numbers that
// an original name already uses, so no two names collide.
func odfCollectNames(j *job, parts []odfMember) (map[string]string, map[string]bool) {
	var order []string
	seen := map[string]bool{}
	bookmarks := map[string]bool{}
	for _, p := range parts {
		if !isODFPart(p.m.name, path.Base(p.m.name)) {
			continue
		}
		plain, err := zipInflate(j, p.m)
		if err != nil || plain == nil {
			continue
		}
		root, err := parseXML(j, plain)
		if err != nil {
			continue
		}
		root.eachElem(func(e *xnode) {
			for _, a := range e.attrs {
				if odfNameFamily(e, a) && a.value != "" {
					if !seen[a.value] {
						seen[a.value] = true
						order = append(order, a.value)
					}
					if a.ns == nsText && a.local == "name" && e.ns == nsText && odfBookmarkElements[e.local] {
						bookmarks[a.value] = true
					}
				}
				if a.ns == nsXML && a.local == "id" && a.value != "" {
					bookmarks[a.value] = true
				}
			}
		})
	}
	names := map[string]string{}
	next := 0
	for _, v := range order {
		if generatedName(v) || builtinName(v) {
			continue
		}
		for {
			next++
			if !seen["n"+itoa(next)] {
				break
			}
		}
		names[v] = "n" + itoa(next)
	}
	return names, bookmarks
}

// renameNames replaces each name in the set with its generated name, and each
// fragment link to a bookmark too. It returns the number of attributes changed.
func renameNames(root *xnode, names map[string]string, bookmarks map[string]bool) int {
	changed := 0
	root.eachElem(func(e *xnode) {
		for i := range e.attrs {
			a := &e.attrs[i]
			switch {
			case odfNameFamily(e, *a):
				if nv, ok := names[a.value]; ok && nv != a.value {
					a.value = nv
					changed++
				}
			case a.ns == nsXLink && a.local == "href" && strings.HasPrefix(a.value, "#"):
				target := a.value[1:]
				if bookmarks[target] {
					if nv, ok := names[target]; ok {
						a.value = "#" + nv
						changed++
					}
				}
			}
		}
	})
	return changed
}
