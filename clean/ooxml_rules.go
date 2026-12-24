package clean

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// Namespaces the OOXML rules look at. Elements and attributes from other
// namespaces that are not in ooxKnownNS are dropped and reported.
const (
	nsW        = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsS        = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	nsP        = "http://schemas.openxmlformats.org/presentationml/2006/main"
	nsP14      = "http://schemas.microsoft.com/office/powerpoint/2010/main"
	nsP188     = "http://schemas.microsoft.com/office/powerpoint/2018/8/main"
	nsX15AC    = "http://schemas.microsoft.com/office/spreadsheetml/2010/11/ac"
	nsThreaded = "http://schemas.microsoft.com/office/spreadsheetml/2018/threadedcomments"
	nsMC       = "http://schemas.openxmlformats.org/markup-compatibility/2006"
)

// ooxKnownNS lists the namespaces of markup that Office writes and that this
// cleaner understands well enough to keep. Element and attribute names from
// any other namespace are removed and reported.
var ooxKnownNS = map[string]bool{
	nsW: true, nsS: true, nsP: true, nsRel: true, nsMC: true, xmlNS: true,
	nsVT: true, nsXSI: true,
	"http://schemas.openxmlformats.org/officeDocument/2006/math":             true,
	"http://schemas.openxmlformats.org/officeDocument/2006/sharedTypes":      true,
	"http://schemas.openxmlformats.org/officeDocument/2006/bibliography":     true,
	"http://schemas.openxmlformats.org/officeDocument/2006/customXml":        true,
	"http://schemas.openxmlformats.org/drawingml/2006/main":                  true,
	"http://schemas.openxmlformats.org/drawingml/2006/picture":               true,
	"http://schemas.openxmlformats.org/drawingml/2006/chart":                 true,
	"http://schemas.openxmlformats.org/drawingml/2006/chartDrawing":          true,
	"http://schemas.openxmlformats.org/drawingml/2006/diagram":               true,
	"http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing": true,
	"http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing":    true,
	"http://schemas.openxmlformats.org/schemaLibrary/2006/main":              true,
	"urn:schemas-microsoft-com:vml":                                          true,
	"urn:schemas-microsoft-com:office:office":                                true,
	"urn:schemas-microsoft-com:office:word":                                  true,
	"urn:schemas-microsoft-com:office:excel":                                 true,
	"urn:schemas-microsoft-com:office:powerpoint":                            true,
	"http://schemas.microsoft.com/office/word/2006/wordml":                   true,
	"http://schemas.microsoft.com/office/word/2010/wordml":                   true,
	"http://schemas.microsoft.com/office/word/2010/wordprocessingDrawing":    true,
	"http://schemas.microsoft.com/office/word/2010/wordprocessingShape":      true,
	"http://schemas.microsoft.com/office/word/2010/wordprocessingCanvas":     true,
	"http://schemas.microsoft.com/office/word/2010/wordprocessingGroup":      true,
	"http://schemas.microsoft.com/office/word/2010/wordprocessingInk":        true,
	"http://schemas.microsoft.com/office/word/2012/wordml":                   true,
	"http://schemas.microsoft.com/office/word/2015/wordml/symex":             true,
	"http://schemas.microsoft.com/office/word/2016/wordml/cid":               true,
	"http://schemas.microsoft.com/office/word/2018/wordml":                   true,
	"http://schemas.microsoft.com/office/word/2018/wordml/cex":               true,
	"http://schemas.microsoft.com/office/word/2020/wordml/sdtdatahash":       true,
	"http://schemas.microsoft.com/office/word/2023/wordml/word16du":          true,
	"http://schemas.microsoft.com/office/drawing/2010/main":                  true,
	"http://schemas.microsoft.com/office/drawing/2014/main":                  true,
	"http://schemas.microsoft.com/office/drawing/2016/11/main":               true,
	"http://schemas.microsoft.com/office/drawing/2016/SVG/main":              true,
	"http://schemas.microsoft.com/office/drawing/2018/hyperlinkcolor":        true,
	"http://schemas.microsoft.com/office/drawing/2012/chart":                 true,
	"http://schemas.microsoft.com/office/drawing/2014/chart":                 true,
	"http://schemas.microsoft.com/office/drawing/2014/chartex":               true,
	"http://schemas.microsoft.com/office/drawing/2017/03/chart":              true,
	"http://schemas.microsoft.com/office/excel/2006/main":                    true,
	"http://schemas.openxmlformats.org/drawingml/2006/lockedCanvas":          true,
	"http://schemas.microsoft.com/office/drawing/2008/diagram":               true,
	"http://schemas.microsoft.com/office/mac/excel/2008/main":                true,
	"http://schemas.microsoft.com/office/mac/office/2008/main":               true,
	"urn:schemas-microsoft-com:mac:vml":                                      true,
	"http://schemas.microsoft.com/office/spreadsheetml/2009/9/main":          true,
	"http://schemas.microsoft.com/office/spreadsheetml/2009/9/ac":            true,
	"http://schemas.microsoft.com/office/spreadsheetml/2010/11/main":         true,
	nsX15AC: true,
	"http://schemas.microsoft.com/office/spreadsheetml/2014/revision":   true,
	"http://schemas.microsoft.com/office/spreadsheetml/2015/02/main":    true,
	"http://schemas.microsoft.com/office/spreadsheetml/2015/revision2":  true,
	"http://schemas.microsoft.com/office/spreadsheetml/2016/revision3":  true,
	"http://schemas.microsoft.com/office/spreadsheetml/2016/revision6":  true,
	"http://schemas.microsoft.com/office/spreadsheetml/2016/revision9":  true,
	"http://schemas.microsoft.com/office/spreadsheetml/2016/revision10": true,
	nsThreaded: true,
	"http://schemas.microsoft.com/office/spreadsheetml/2017/richdata": true,
	nsP14: true,
	"http://schemas.microsoft.com/office/powerpoint/2012/main":   true,
	"http://schemas.microsoft.com/office/powerpoint/2015/9/main": true,
	nsP188: true,
	"http://schemas.microsoft.com/office/2006/coverPageProps": true,
}

// ooxTally counts what the rules change in one part, so the report has one
// line per kind and part rather than one per element.
type ooxTally struct {
	j   *job
	loc string
	m   map[string]*ooxTallyItem
}

type ooxTallyItem struct {
	kind    Kind
	what    string
	n       int
	removed bool
}

func newTally(j *job, loc string) *ooxTally {
	return &ooxTally{j: j, loc: loc, m: map[string]*ooxTallyItem{}}
}

// add records n items. removed says whether they were removed (true) or kept.
func (t *ooxTally) add(removed bool, kind Kind, what string, n int) {
	if n <= 0 {
		return
	}
	key := fmt.Sprintf("%t|%s|%s", removed, kind, what)
	if it := t.m[key]; it != nil {
		it.n += n
		return
	}
	t.m[key] = &ooxTallyItem{kind: kind, what: what, n: n, removed: removed}
}

// flush writes the tallies to the job's report in a fixed order.
func (t *ooxTally) flush() {
	keys := make([]string, 0, len(t.m))
	for k := range t.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		it := t.m[k]
		loc := t.loc + ": " + it.what
		if it.removed {
			t.j.remove(it.kind, loc, it.n)
		} else {
			t.j.keep(it.kind, loc, it.n)
		}
	}
}

// cleanXMLPart parses one kept XML part, applies the rules for every family
// (each rule checks its own namespaces, so they do not overlap), drops the
// references to removed relationships and checks that no reference dangles.
func (p *ooxPlan) cleanXMLPart(name string) ([]byte, error) {
	root, st, err := p.parsePart(name)
	if err != nil {
		return nil, err
	}
	p.renameRefs(root, name)
	t := newTally(p.j, name)
	t.add(true, KindComment, "XML comments", st.comments)
	t.add(true, KindUnknownBlock, "processing instructions", st.procs)
	steps := []func(*xmlNode, *ooxTally) error{
		ooxRefuseDocPropStep,
		p.leakRules,
		p.commonRules,
		p.wordRules,
		p.sheetRules,
		p.pptRules,
		extensionStep,
		vocabularyStep,
	}
	for _, step := range steps {
		if err := step(root, t); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	for _, id := range p.dropRels[name] {
		if err := dropRelRefs(root, id, t); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	pruneEmpty(root, nsP, "custDataLst")
	pruneEmpty(root, nsS, "externalReferences")
	if err := checkRelRefs(root, p.keptRels[name], name); err != nil {
		return nil, err
	}
	t.flush()
	return marshalXML(root), nil
}

// commonRules applies to every XML part. It removes revision ids, dates and
// initials on comments and tracked changes, user ids, absolute paths, and
// elements or attributes from unknown namespaces. It anonymises author names.
func (p *ooxPlan) commonRules(root *xmlNode, t *ooxTally) error {
	declared := ooxDeclaredPrefixes(root)
	renameGuides(root)
	renameVMLTypes(root)
	p.typeErr = nil
	fn := func(e *xmlNode) xmlEdit {
		// An element with no namespace is not part of any schema we know. The
		// root may have none (a VML drawing's root is <xml>), so it is kept.
		if e != root && e.space == "" {
			t.add(true, KindUnknownBlock, "element without a namespace", 1)
			return xmlDrop
		}
		if e.space != "" && !ooxKnownNS[e.space] {
			t.add(true, KindUnknownBlock, "element from unknown namespace "+e.space, 1)
			return xmlDrop
		}
		if e.space == nsS && (e.local == "xmlColumnPr" || e.local == "xmlCellPr" || e.local == "xmlPr" || e.local == "singleXmlCells" || e.local == "singleXmlCell") {
			// Bindings of cells and columns to the XML mapping, which is removed.
			t.add(true, KindUserData, "binding of cells to a removed XML mapping", 1)
			return xmlDrop
		}
		if e.is(nsS, "webPublishItem") {
			// Web publishing settings name the source range and the destination
			// file. They are not needed to read the workbook.
			t.add(true, KindAttachment, "web publishing settings removed", 1)
			return xmlDrop
		}
		if e.is(nsX15AC, "absPath") {
			t.add(true, KindDevice, "absolute path of the file (x15ac:absPath)", 1)
			return xmlDrop
		}
		out := e.attrs[:0]
		for _, a := range e.attrs {
			if a.prefix == "xmlns" || (a.prefix == "" && a.local == "xmlns") {
				// A declaration of a namespace the cleaner does not know is removed:
				// nothing in the output uses it, and its URI could carry text.
				if !ooxKnownNamespace(a.value) {
					t.add(true, KindStructure, "namespace declaration of an unknown namespace removed", 1)
					continue
				}
				out = append(out, a)
				continue
			}
			if a.space != "" && !ooxKnownNS[a.space] {
				t.add(true, KindUnknownBlock, "attribute from unknown namespace "+a.space, 1)
				continue
			}
			if e.space == nsS && e.local == "table" && a.local == "tableType" && a.value == "xml" {
				// An XML table is bound to the removed mapping; it becomes a plain table.
				t.add(true, KindUserData, "table bound to a removed XML mapping made a plain table", 1)
				continue
			}
			if a.space == nsMC && a.local == "Ignorable" {
				// Only prefixes the part declares for a known namespace may stay.
				v := ooxIgnorableKept(a.value, declared)
				if v == "" {
					t.add(true, KindUnknownBlock, "mc:Ignorable naming no known namespace dropped", 1)
					continue
				}
				a.value = v
			}
			value, keep, why := p.attrValue(e, a, declared)
			if !keep {
				t.add(true, KindUnknownBlock, "attribute dropped ("+why+"): "+a.local, 1)
				continue
			}
			a.value = value
			if why != "" {
				t.add(false, KindUserData, "free text kept: "+e.local+"@"+a.local, 1)
			}
			switch {
			case strings.HasPrefix(a.local, "rsid"):
				t.add(true, KindHistory, "revision ids (rsid)", 1)
				continue
			case a.local == "initials":
				t.add(true, KindAuthor, "initials on comments and changes", 1)
				continue
			case a.local == "date" || a.local == "dateUtc" || a.local == "dT" || a.local == "dt":
				t.add(true, KindDates, "dates on comments and changes", 1)
				continue
			case a.local == "userId":
				t.add(true, KindAuthor, "user ids", 1)
				continue
			case a.local == "author":
				if a.value != "Author" {
					t.add(true, KindAuthor, "author names (replaced with Author)", 1)
				}
				a.value = "Author"
			}
			out = append(out, a)
		}
		e.attrs = out
		return p.textSlots(e, t)
	}
	// editTree visits children only, so the root's attributes go through the
	// same rules here. The root's element-level result is ignored.
	fn(root)
	editTree(root, fn)
	return p.typeErr
}

// wordRules handles WordprocessingML: tracked changes, comment anchors, hidden
// text, bookmark names, document variables and mail merge sources.
func (p *ooxPlan) wordRules(root *xmlNode, t *ooxTally) error {
	hide := p.j.opts.RemoveHiddenContent
	editTree(root, func(e *xmlNode) xmlEdit {
		if e.space != nsW {
			return xmlKeep
		}
		switch e.local {
		case "ins", "moveTo":
			if hide {
				t.add(true, KindHidden, "tracked insertions accepted", 1)
				return xmlUnwrap
			}
			t.add(false, KindHidden, "tracked insertions kept (author and date anonymised)", 1)
		case "del", "moveFrom":
			if hide {
				t.add(true, KindHidden, "tracked deletions accepted", 1)
				return xmlDrop
			}
			t.add(false, KindHidden, "tracked deletions kept (author and date anonymised)", 1)
		case "rPrChange", "pPrChange", "sectPrChange", "tblPrChange", "trPrChange", "tcPrChange",
			"tblGridChange", "tblPrExChange", "numberingChange", "cellIns", "cellDel":
			if hide {
				t.add(true, KindHidden, "property changes accepted", 1)
				return xmlDrop
			}
			t.add(false, KindHidden, "property changes kept (author and date anonymised)", 1)
		case "moveFromRangeStart", "moveFromRangeEnd", "moveToRangeStart", "moveToRangeEnd":
			if hide {
				return xmlDrop
			}
		case "commentRangeStart", "commentRangeEnd", "commentReference":
			if hide {
				t.add(true, KindComment, "comment anchors", 1)
				return xmlDrop
			}
		case "r":
			if hasVanish(e) {
				if hide {
					t.add(true, KindHidden, "hidden text (w:vanish)", 1)
					return xmlDrop
				}
				t.add(false, KindHidden, "hidden text kept (w:vanish)", 1)
			}
		case "dataBinding":
			t.add(true, KindStructure, "data binding to a removed custom XML part", 1)
			return xmlDrop
		case "rsids":
			t.add(true, KindHistory, "revision id table", 1)
			return xmlDrop
		case "docVars":
			t.add(true, KindUserData, "document variables", 1)
			return xmlDrop
		case "mailMerge":
			t.add(true, KindAttachment, "mail merge data source (file paths)", 1)
			return xmlDrop
		case "bookmarkStart", "bookmarkEnd":
			if n, ok := e.attr(nsW, "name"); ok {
				renamed := bookmarkName(n)
				if renamed != n {
					e.setAttr(nsW, "name", renamed)
					t.add(true, KindUserData, "bookmark names (replaced with generated names)", 1)
				}
			}
		case "hyperlink":
			if a, ok := e.attr(nsW, "anchor"); ok {
				e.setAttr(nsW, "anchor", bookmarkName(a))
			}
		case "fldSimple":
			if in, ok := e.attr(nsW, "instr"); ok {
				if repl, finding := judgeInstruction(in); repl != "" {
					in = repl
					t.add(true, KindProvenance, finding, 1)
				}
				e.setAttr(nsW, "instr", renameFieldBookmarks(in))
			}
		case "instrText":
			for _, k := range e.kids {
				if k.kind == xmlText {
					k.text = renameFieldBookmarks(k.text)
				}
			}
		}
		return xmlKeep
	})
	return nil
}

// hasVanish reports whether a run's own properties mark it as hidden text.
func hasVanish(r *xmlNode) bool {
	rpr := findChild(r, nsW, "rPr")
	return rpr != nil && findChild(rpr, nsW, "vanish") != nil
}

// isGeneratedBookmark reports whether name is one Word generates (_Ref1,
// _Toc2, _Hlk3, _Hlt4, _NoteRef5, _GoBack) or one this cleaner generates
// (_b followed by 12 lower-case hex digits). Anything else is a name a person
// chose and may contain private text, so it is replaced.
func isGeneratedBookmark(name string) bool {
	if name == "_GoBack" {
		return true
	}
	if len(name) == 14 && strings.HasPrefix(name, "_b") && isLowerHex(name[2:]) {
		return true
	}
	for _, prefix := range []string{"_Ref", "_Toc", "_Hlk", "_Hlt", "_NoteRef"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok && isDigits(rest) {
			return true
		}
	}
	return false
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return s != ""
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// bookmarkName returns the name a bookmark keeps in the output. A chosen name is
// replaced by a hash of itself, so references to it still match.
func bookmarkName(name string) string {
	if isGeneratedBookmark(name) {
		return name
	}
	h := sha256.Sum256([]byte(name))
	return "_b" + hex.EncodeToString(h[:6])
}

// renameFieldBookmarks rewrites the bookmark named by a REF, PAGEREF or NOTEREF
// field so that it still names the renamed bookmark. The keyword must stand
// alone, be followed by white space, and be followed by the bookmark name.
func renameFieldBookmarks(instr string) string {
	var b strings.Builder
	for i := 0; i < len(instr); {
		if kw := fieldKeywordLen(instr, i); kw > 0 {
			j := i + kw
			k := j
			for k < len(instr) && isRegexSpace(instr[k]) {
				k++
			}
			e := k
			for e < len(instr) && !isRegexSpace(instr[e]) {
				e++
			}
			if k > j && e > k {
				b.WriteString(instr[i:k])
				b.WriteString(bookmarkName(instr[k:e]))
				i = e
				continue
			}
		}
		b.WriteByte(instr[i])
		i++
	}
	return b.String()
}

// fieldKeywordLen returns the length of a REF, PAGEREF or NOTEREF keyword that
// starts at i and is not part of a longer word, or 0.
func fieldKeywordLen(s string, i int) int {
	if i > 0 && isWordByte(s[i-1]) {
		return 0
	}
	for _, kw := range []string{"REF", "PAGEREF", "NOTEREF"} {
		if i+len(kw) <= len(s) && asciiUpperEqual(s[i:i+len(kw)], kw) {
			if i+len(kw) == len(s) || !isWordByte(s[i+len(kw)]) {
				return len(kw)
			}
		}
	}
	return 0
}

// asciiUpperEqual compares s with the upper-case ASCII word kw, ignoring case.
// strings.EqualFold is avoided: it pulls the Unicode case tables into the
// Java build, which cannot compile them.
func asciiUpperEqual(s, kw string) bool {
	if len(s) != len(kw) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != kw[i] {
			return false
		}
	}
	return true
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// isRegexSpace matches the white space the field rule treats as a separator.
func isRegexSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// sheetRules handles SpreadsheetML: workbook history and sharing, external
// references, hidden sheets (renumbering the sheet indexes that remain),
// legacy and threaded comment authors, and data connections.
func (p *ooxPlan) sheetRules(root *xmlNode, t *ooxTally) error {
	var err error
	remap := func(i int) (int, bool) {
		if p.removedIx[i] {
			return 0, false
		}
		n := i
		for k := range p.removedIx {
			if k < i {
				n--
			}
		}
		return n, true
	}
	root.walk(func(e *xmlNode) {
		switch {
		case e.is(nsS, "fileVersion"):
			for _, a := range []string{"lastEdited", "lowestEdited", "rupBuild"} {
				t.add(true, KindHistory, "editing history and build number", e.delAttr("", a))
			}
		case e.is(nsS, "fileSharing"):
			t.add(true, KindAuthor, "file sharing user name", 1)
		case e.is(nsS, "f"), e.is(nsS, "definedName"), e.is(nsS, "formula"), e.is(nsS, "formula1"), e.is(nsS, "formula2"):
			f := e.textContent()
			if (e.local == "f" && hasExternalRef(f) || formulaHasDDE(f)) && err == nil {
				err = fmt.Errorf("%w: formula refers to an external workbook or program", ErrUnsupported)
			}
			if formulaCallsOut(f) {
				t.add(false, KindScript, callsOutNote, 1)
			}
		}
	})
	if err != nil {
		return err
	}
	editTree(root, func(e *xmlNode) xmlEdit {
		// A data connection id names an external source. The connection part is
		// dropped; the cached cell values stay, and a pivot table or table keeps
		// its last-loaded data but loses its link to refresh from the source.
		if e.delAttr("", "connectionId") > 0 {
			t.add(true, KindAttachment, "data connection id removed (cached values kept)", 1)
		}
		if e.is(nsS, "fileSharing") {
			return xmlDrop
		}
		if e.is(nsS, "definedName") {
			if hasExternalRef(e.textContent()) {
				t.add(true, KindAttachment, "defined name that refers to an external workbook", 1)
				return xmlDrop
			}
			if v, ok := e.attr("", "localSheetId"); ok && p.removedIndex(v) {
				t.add(true, KindHidden, "defined name scoped to a removed hidden sheet", 1)
				return xmlDrop
			}
		}
		if e.is(nsS, "authors") {
			for _, a := range e.kids {
				if a.is(nsS, "author") {
					a.kids = []*xmlNode{{kind: xmlText, text: "Author"}}
				}
			}
		}
		if e.is(nsThreaded, "person") {
			if v, ok := e.attr("", "displayName"); ok && v != "Author" {
				e.setAttr("", "displayName", "Author")
				t.add(true, KindAuthor, "comment author display names (replaced with Author)", 1)
			}
		}
		return xmlKeep
	})
	// Hidden sheets that were removed: fix localSheetId and the view indexes.
	root.walk(func(e *xmlNode) {
		if err != nil || len(p.removedIx) == 0 {
			return
		}
		switch {
		case e.is(nsS, "definedName"):
			v, ok := e.attr("", "localSheetId")
			if !ok {
				return
			}
			var i int
			if _, scanErr := fmt.Sscanf(v, "%d", &i); scanErr != nil {
				return
			}
			n, keep := remap(i)
			if !keep {
				return
			}
			e.setAttr("", "localSheetId", fmt.Sprint(n))
		case e.is(nsS, "workbookView"):
			for _, a := range []string{"activeTab", "firstSheet"} {
				v, ok := e.attr("", a)
				if !ok {
					continue
				}
				var i int
				if _, scanErr := fmt.Sscanf(v, "%d", &i); scanErr != nil {
					continue
				}
				n, keep := remap(i)
				if !keep {
					n = 0
				}
				e.setAttr("", a, fmt.Sprint(n))
			}
		}
	})
	return err
}

// removedIndex reports whether a localSheetId names a removed hidden sheet.
func (p *ooxPlan) removedIndex(v string) bool {
	var i int
	if _, err := fmt.Sscanf(v, "%d", &i); err != nil {
		return false
	}
	return p.removedIx[i]
}

// hasExternalRef reports whether s holds a reference to another workbook, such
// as [1]Sheet1!A1: a bracketed index of one or more digits.
func hasExternalRef(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '[' {
			continue
		}
		j := i + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j > i+1 && j < len(s) && s[j] == ']' {
			return true
		}
	}
	return false
}

// pptRules handles PresentationML: hidden slides removed from the section list,
// presentation property extensions, and comment author names.
func (p *ooxPlan) pptRules(root *xmlNode, t *ooxTally) error {
	if root.is(nsP, "presentation") && len(p.removedID) > 0 {
		editTree(root, func(e *xmlNode) xmlEdit {
			if e.is(nsP14, "sldId") {
				if id, _ := e.attr("", "id"); p.removedID[id] {
					t.add(true, KindHidden, "hidden slide listed in a section", 1)
					return xmlDrop
				}
			}
			return xmlKeep
		})
	}
	if root.is(nsP, "presentationPr") || root.is(nsP, "presProps") {
		editTree(root, func(e *xmlNode) xmlEdit {
			if e.is(nsP, "extLst") {
				t.add(true, KindStructure, "presentation property extension list", 1)
				return xmlDrop
			}
			return xmlKeep
		})
	}
	root.walk(func(e *xmlNode) {
		switch {
		case e.is(nsP, "cmAuthor"), e.is(nsP188, "author"):
			if v, ok := e.attr("", "name"); ok && v != "Author" {
				e.setAttr("", "name", "Author")
				t.add(true, KindAuthor, "comment author names (replaced with Author)", 1)
			}
		}
	})
	return nil
}

// dropRelRefs removes the references to a relationship that is being dropped
// from one part. A reference the cleaner knows how to remove is removed (a link
// attribute, a slide list entry, a printer or tag element). Any other reference
// refuses the file, because removing it would change the content.
func dropRelRefs(root *xmlNode, rid string, t *ooxTally) error {
	attrRemove := map[string]bool{
		"hyperlink": true, "hlinkClick": true, "hlinkHover": true, "hlinkMouseOver": true, "pageSetup": true,
		// A picture linked from outside the file keeps its frame and alt text
		// without the image; the render gate checks the result.
		"blip": true, "imagedata": true,
	}
	elemRemove := map[string]bool{
		"attachedTemplate": true, "tags": true, "commentRel": true, "sldId": true, "sld": true,
		"externalData": true, "legacyDrawing": true, "legacyDrawingHF": true, "externalReference": true,
		"userShapes": true, "sheet": true, "printerSettings": true,
	}
	var err error
	editTree(root, func(e *xmlNode) xmlEdit {
		found := false
		for _, a := range e.attrs {
			if a.space == nsRel && a.value == rid {
				found = true
			}
		}
		if !found || err != nil {
			return xmlKeep
		}
		// A linked DrawingML picture (r:link) changes the text flow when its link
		// is removed (shp-inline-shape-access.docx), so only embedded and VML
		// pictures are dropped to a placeholder.
		linked := e.local == "blip" && hasRelAttr(e, rid, "link")
		switch {
		case attrRemove[e.local] && !linked:
			kept := e.attrs[:0]
			for _, a := range e.attrs {
				if a.space != nsRel || a.value != rid {
					kept = append(kept, a)
				}
			}
			e.attrs = kept
			t.add(true, KindStructure, "link or setting that pointed to a removed part", 1)
			return xmlKeep
		case elemRemove[e.local]:
			t.add(true, KindStructure, "reference to a removed part", 1)
			return xmlDrop
		}
		err = fmt.Errorf("%w: <%s> refers to relationship %s, which is removed", ErrUnsupported, e.local, rid)
		return xmlKeep
	})
	return err
}

// checkRelRefs confirms that every relationship reference in a part names a
// relationship the output keeps.
func checkRelRefs(root *xmlNode, kept []ooxRel, part string) error {
	ok := map[string]bool{}
	for _, r := range kept {
		ok[r.id] = true
	}
	var err error
	root.walk(func(e *xmlNode) {
		for _, a := range e.attrs {
			// An empty r:id means "no relationship", e.g. a slide-jump hyperlink.
			if a.space == nsRel && a.value != "" && !ok[a.value] && err == nil {
				err = fmt.Errorf("%w: %s refers to relationship %q, which the output does not keep", ErrMalformed, part, a.value)
			}
		}
	})
	return err
}

// pruneEmpty removes elements with this name and no children, below root.
func pruneEmpty(root *xmlNode, space, local string) {
	editTree(root, func(e *xmlNode) xmlEdit {
		if e.is(space, local) && len(e.kids) == 0 {
			return xmlDrop
		}
		return xmlKeep
	})
}

// ooxRefuseDocPropBinding refuses a content control bound to a document
// property (Company, creator and the other core and extended properties). The
// cleaner removes those properties, and the bound text then renders
// differently, so the file cannot be cleaned without changing what it shows.
func ooxRefuseDocPropBinding(root *xmlNode) error {
	var bad string
	root.walk(func(e *xmlNode) {
		if bad != "" || e.space != nsW || e.local != "dataBinding" {
			return
		}
		mapping, _ := e.attr(nsW, "prefixMappings")
		if strings.Contains(mapping, "/extended-properties") || strings.Contains(mapping, "/core-properties") {
			bad, _ = e.attr(nsW, "xpath")
		}
	})
	if bad != "" {
		return fmt.Errorf("%w: content control bound to a document property (%s); removing the property would change the text shown", ErrUnsupported, bad)
	}
	return nil
}

// ooxRefuseDocPropStep runs before any attribute is removed, so the binding
// still shows the property it reads.
func ooxRefuseDocPropStep(root *xmlNode, _ *ooxTally) error {
	return ooxRefuseDocPropBinding(root)
}

// hasRelAttr reports whether e has the relationship attribute local name set to rid.
func hasRelAttr(e *xmlNode, rid, local string) bool {
	for _, a := range e.attrs {
		if a.space == nsRel && a.local == local && a.value == rid {
			return true
		}
	}
	return false
}
