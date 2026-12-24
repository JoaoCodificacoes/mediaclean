package clean

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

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
	neutraliseFields(root, t)
	objects := 0
	editTree(root, func(e *xmlNode) xmlEdit {
		if e.kind != xmlElem {
			return xmlKeep
		}
		// Picture, shape and object names: Word writes the inserted file's name
		// or full path here. The name is numbered by position, not taken from the
		// id, so no input value reaches the output. Alternative text (descr,
		// title) is kept and listed.
		if e.local == "cNvPr" || e.local == "docPr" {
			if cur, ok := e.attr("", "name"); ok {
				objects++
				if want := "Object " + strconv.Itoa(objects); cur != want {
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
		if e.is(nsW, "tag") {
			t.add(true, KindUserData, "content control tags removed", 1)
			return xmlDrop
		}
		if e.is(nsW, "alias") {
			t.add(false, KindUserData, "content control titles kept (shown by Word)", 1)
		}
		// Revision fingerprints, like rsids. paraId and durableId are renumbered
		// in every part, so the comment links that use them stay intact. textId
		// is referenced by nothing and is removed.
		if e.delAttr(nsW14, "textId") > 0 {
			t.add(true, KindHistory, "revision fingerprints (textId) removed", 1)
		}
		for _, a := range []struct{ space, local string }{
			{nsW14, "paraId"}, {nsW15, "paraId"}, {nsW15, "paraIdParent"},
		} {
			if v, ok := e.attr(a.space, a.local); ok {
				p.renumberAttr(e, a.space, a.local, v, p.ids.paraID, t)
			}
		}
		for _, a := range []struct{ space, local string }{
			{nsW15, "durableId"}, {nsW16CID, "durableId"},
		} {
			if v, ok := e.attr(a.space, a.local); ok {
				p.renumberAttr(e, a.space, a.local, v, p.ids.durableID, t)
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

// fieldState is one field being read: its instruction fragments, in order, and
// whether the reader is still in the instruction (before separate).
type fieldState struct {
	instr   []*xmlNode
	inInstr bool
}

// neutraliseFields reads the field characters and instruction text of the whole
// document in order, so that an instruction Word split over several runs (even
// across paragraphs) is judged whole. A field whose target is a local or
// network file loses its instruction text in every fragment; its result runs
// and field characters stay, so the document stays valid.
func neutraliseFields(root *xmlNode, t *ooxTally) {
	var stack []*fieldState
	root.walk(func(e *xmlNode) {
		switch {
		case e.is(nsW, "fldChar"):
			v, _ := e.attr(nsW, "fldCharType")
			switch v {
			case "begin":
				stack = append(stack, &fieldState{inInstr: true})
			case "separate":
				if n := len(stack); n > 0 {
					stack[n-1].inInstr = false
				}
			case "end":
				if n := len(stack); n > 0 {
					f := stack[n-1]
					stack = stack[:n-1]
					finishField(f, t)
				}
			}
		case e.is(nsW, "instrText") || e.is(nsW, "delInstrText"):
			if n := len(stack); n > 0 && stack[n-1].inInstr {
				stack[n-1].instr = append(stack[n-1].instr, e)
			}
		}
	})
}

// finishField decides one whole instruction. The joined text is judged, then
// either the file switch is removed from FILENAME, or every fragment is cleared
// except the first, which keeps a single space.
func finishField(f *fieldState, t *ooxTally) {
	if len(f.instr) == 0 {
		return
	}
	var joined strings.Builder
	for _, n := range f.instr {
		if len(n.kids) > 0 && n.kids[0].kind == xmlText {
			joined.WriteString(n.kids[0].text)
		}
	}
	repl, finding := judgeInstruction(joined.String())
	if repl == "" {
		return
	}
	setFragments(f.instr, repl)
	t.add(true, KindProvenance, finding, 1)
}

// judgeInstruction decides one whole field instruction. It returns the
// replacement text and the finding, or an empty replacement when the
// instruction stays. A FILENAME path switch is removed; a field whose target is
// a local or network file becomes a space, so the result stays and the path
// does not.
func judgeInstruction(text string) (string, string) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return "", ""
	}
	// Word also reads a keyword that a quote or a switch follows without a space.
	name := fields[0]
	if i := strings.IndexAny(name, "\"\\"); i > 0 {
		name = name[:i]
	}
	switch strings.ToUpper(name) {
	case "FILENAME":
		if hasSwitch(fields, "\\p") {
			return " FILENAME " + removeSwitch(fields[1:], "\\p"), "FILENAME field path switch removed (result kept)"
		}
	case "INCLUDETEXT", "INCLUDEPICTURE", "INCLUDE", "LINK", "DDE", "DDEAUTO", "EMBED", "IMPORT", "DATABASE", "RD":
		// These load their target when the document opens or is updated. The target can
		// follow a switch or be the result of a field inside this one, so it is not looked at.
		if strings.TrimSpace(text) == name {
			return "", ""
		}
		return " ", "field that loads a local, network or web target removed (result kept)"
	case "HYPERLINK":
		if len(fields) < 2 {
			return "", ""
		}
		target := strings.Trim(fields[1], "\"")
		if target == "" || strings.HasPrefix(target, "\\") && len(target) == 2 || strings.HasPrefix(target, "\\l") {
			return "", "" // an internal bookmark jump names no file
		}
		// A HYPERLINK field only goes to its address when clicked.
		if isWebTarget(target) {
			return "", ""
		}
		return " ", "field that loads a local, network or web target removed (result kept)"
	}
	return "", ""
}

// setFragments puts text in the first instruction fragment and clears the rest.
func setFragments(frags []*xmlNode, text string) {
	for i, n := range frags {
		if len(n.kids) == 0 || n.kids[0].kind != xmlText {
			continue
		}
		if i == 0 {
			n.kids[0].text = text
		} else {
			n.kids = nil
		}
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

// idMaps maps each paraId and durableId value to its sequential replacement.
type idMaps struct {
	paraID    map[string]string
	durableID map[string]string
}

// buildIDMaps numbers every paraId and durableId in the package from 1, in
// sorted part order and then document order. A value seen again keeps its
// number, so a second clean renumbers nothing new.
func buildIDMaps(j *job, pkg *ooxPackage, maxNodes int) (*idMaps, error) {
	ids := &idMaps{paraID: map[string]string{}, durableID: map[string]string{}}
	names := make([]string, 0, len(pkg.parts))
	for name := range pkg.parts {
		if strings.HasSuffix(name, ".xml") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		// Most parts have no identifier, and parsing a large one takes seconds. An
		// attribute name is always written in full, so a search for it is enough.
		data := pkg.parts[name].data
		if !bytes.Contains(data, []byte("paraId")) && !bytes.Contains(data, []byte("durableId")) {
			continue
		}
		root, _, err := parseXMLSafe(j, data, maxNodes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		root.walk(func(e *xmlNode) {
			for _, a := range []struct {
				space, local string
				m            map[string]string
			}{
				{nsW14, "paraId", ids.paraID}, {nsW15, "paraId", ids.paraID},
				{nsW15, "paraIdParent", ids.paraID},
				{nsW15, "durableId", ids.durableID}, {nsW16CID, "durableId", ids.durableID},
			} {
				if v, ok := e.attr(a.space, a.local); ok && v != "" {
					if _, seen := a.m[v]; !seen {
						a.m[v] = fmt.Sprintf("%08X", len(a.m)+1)
					}
				}
			}
		})
	}
	return ids, nil
}

// renumberAttr sets an identifier attribute to its sequential replacement. An
// identifier that no part declares is removed.
func (p *ooxPlan) renumberAttr(e *xmlNode, space, local, v string, m map[string]string, t *ooxTally) {
	nv, ok := m[v]
	if !ok {
		e.delAttr(space, local)
		t.add(true, KindHistory, "identifier with no declaration removed", 1)
		return
	}
	if nv != v {
		e.setAttr(space, local, nv)
		t.add(false, KindHistory, "revision identifiers renumbered (kept, links intact)", 1)
	}
}
