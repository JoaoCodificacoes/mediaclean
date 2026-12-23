package clean

import "strings"

// Namespaces of the attributes and elements that carry author text, names or
// revision fingerprints.
const (
	nsWP     = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	nsW14    = "http://schemas.microsoft.com/office/word/2010/wordml"
	nsW15    = "http://schemas.microsoft.com/office/word/2012/wordml"
	nsW16CID = "http://schemas.microsoft.com/office/word/2016/wordml/cid"
)

// leakRules removes text that identifies a person or a machine but is not
// metadata in a docProps part: object names, local field targets, content
// control tags and macros, revision fingerprints and macro-only code names.
// Every removal or neutralisation is reported.
func (p *ooxPlan) leakRules(root *xmlNode, t *ooxTally) error {
	macro := strings.Contains(p.ctOf(p.main), "macroEnabled")
	dropFormFieldText(root, t)
	editTree(root, func(e *xmlNode) xmlEdit {
		if e.kind != xmlElem {
			return xmlKeep
		}
		// Picture, shape and object names: Word writes the inserted file's name
		// or full path here. Alternative text (descr, title) is kept and listed.
		if e.local == "cNvPr" || e.local == "docPr" {
			if cur, ok := e.attr("", "name"); ok {
				id, _ := e.attr("", "id")
				if want := neutralName(id); cur != want {
					e.setAttr("", "name", want)
					t.add(true, KindUserData, "picture and object names replaced", 1)
				}
			}
			if _, ok := e.attr("", "descr"); ok {
				t.add(false, KindUserData, "alternative text kept (descr)", 1)
			}
			if _, ok := e.attr("", "title"); ok {
				t.add(false, KindUserData, "alternative text kept (title)", 1)
			}
		}
		if e.is(nsW, "instrText") || e.is(nsW, "delInstrText") {
			neutraliseFieldText(e, t)
		}
		if e.is(nsW, "tag") {
			t.add(true, KindUserData, "content control tags removed", 1)
			return xmlDrop
		}
		if e.is(nsW, "alias") {
			t.add(false, KindUserData, "content control titles kept (shown by Word)", 1)
		}
		// Revision fingerprints, like rsids: keyed to the edit session, not the
		// content. The comment part references use the same attributes, so they
		// are removed everywhere and the references go with them.
		for _, a := range []struct{ space, local string }{
			{nsW14, "paraId"}, {nsW14, "textId"},
			{nsW15, "paraId"}, {nsW15, "paraIdParent"}, {nsW15, "durableId"},
			{nsW16CID, "durableId"},
		} {
			if e.delAttr(a.space, a.local) > 0 {
				t.add(true, KindHistory, "revision fingerprints (paraId, textId, durableId) removed", 1)
			}
		}
		if e.is(nsS, "definedName") {
			// Free text the author typed for a name: its comment, description,
			// help text, status bar text and custom menu.
			for _, a := range []string{"comment", "description", "help", "statusBar", "customMenu"} {
				if e.delAttr("", a) > 0 {
					t.add(true, KindUserData, "defined name free text removed ("+a+")", 1)
				}
			}
		}
		if e.is(nsS, "definedName") {
			if v, ok := e.attr("", "hidden"); ok && (v == "1" || v == "true") {
				t.add(false, KindHidden, "hidden defined name kept (listed)", 1)
			}
		}
		if (e.is(nsS, "workbookPr") || e.is(nsS, "sheetPr")) && !macro {
			if e.delAttr("", "codeName") > 0 {
				t.add(true, KindDevice, "workbook and sheet code names removed (no macros)", 1)
			}
		} else if (e.is(nsS, "workbookPr") || e.is(nsS, "sheetPr")) && macro {
			if _, ok := e.attr("", "codeName"); ok {
				t.add(false, KindScript, "code names kept for macros (listed)", 1)
			}
		}
		if e.is(nsP, "cSld") && e.delAttr("", "name") > 0 {
			t.add(true, KindUserData, "slide and layout names removed", 1)
		}
		return xmlKeep
	})
	return nil
}

// dropFormFieldText removes the name, help text, status text and macro names
// of legacy form fields (w:ffData). Macro names are reported as scripts.
func dropFormFieldText(root *xmlNode, t *ooxTally) {
	root.walk(func(e *xmlNode) {
		if !e.is(nsW, "ffData") {
			return
		}
		kept := e.kids[:0]
		for _, k := range e.kids {
			if k.kind == xmlElem && k.space == nsW {
				switch k.local {
				case "name", "helpText", "statusText":
					t.add(true, KindUserData, "form field name and help text removed", 1)
					continue
				case "entryMacro", "exitMacro":
					t.add(true, KindScript, "form field macro name removed", 1)
					continue
				}
			}
			kept = append(kept, k)
		}
		e.kids = kept
	})
}

// neutralName is a generated picture or object name that carries no file name.
func neutralName(id string) string {
	if id == "" {
		return "Object"
	}
	return "Object " + id
}

// neutraliseFieldText removes a field instruction whose target is a local or
// network file, or a macro, and keeps the displayed result. A FILENAME field
// loses its \p switch, which would print the full path.
func neutraliseFieldText(e *xmlNode, t *ooxTally) {
	if len(e.kids) == 0 || e.kids[0].kind != xmlText {
		return
	}
	instr := e.kids[0].text
	fields := strings.Fields(instr)
	if len(fields) == 0 {
		return
	}
	switch strings.ToUpper(fields[0]) {
	case "FILENAME":
		if hasSwitch(fields, "\\p") {
			e.kids[0].text = " FILENAME " + removeSwitch(fields[1:], "\\p")
			t.add(true, KindProvenance, "FILENAME field path switch removed (result kept)", 1)
		}
	case "INCLUDETEXT", "INCLUDEPICTURE", "INCLUDE", "LINK", "DDE", "DDEAUTO", "HYPERLINK", "EMBED", "IMPORT":
		if len(fields) < 2 {
			return
		}
		// Word can split one instruction across runs. A fragment with an open
		// quote has no whole target, and blanking it breaks the fields around it.
		if strings.Count(instr, "\"")%2 == 1 {
			return
		}
		target := strings.Trim(fields[1], "\"")
		if target == "" {
			return
		}
		if strings.HasPrefix(target, "\\l") || strings.HasPrefix(target, "\\") && len(target) == 2 {
			return // an internal bookmark jump names no file
		}
		if isWebTarget(target) {
			return
		}
		e.kids[0].text = " "
		t.add(true, KindProvenance, "field to a local or network target removed (result kept)", 1)
	}
}

func hasSwitch(fields []string, sw string) bool {
	for _, f := range fields {
		if f == sw {
			return true
		}
	}
	return false
}

func removeSwitch(fields []string, sw string) string {
	var keep []string
	for _, f := range fields {
		if f != sw {
			keep = append(keep, f)
		}
	}
	return strings.Join(keep, " ")
}

// isWebTarget reports whether a field target is a web or mail address, the only
// kind that does not name a file on the author's machine.
func isWebTarget(s string) bool {
	l := strings.ToLower(s)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "mailto:")
}
