package clean

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
)

// Lists of names that the OOXML rules keep, read from real files. Each file is
// one name per line, sorted, and searched by binary search. A name that no
// file in the corpus uses is not in the list, so it is dropped.

//go:embed ooxml_latent.txt
var ooxLatentText string

//go:embed ooxml_compat.txt
var ooxCompatText string

//go:embed ooxml_tablestyles.txt
var ooxTableStylesText string

var (
	ooxKindsOnce    sync.Once
	ooxLatentNames  []string
	ooxCompatNames  []string
	ooxBuiltinTable []string
)

func ooxKindLists() {
	ooxKindsOnce.Do(func() {
		ooxLatentNames = splitLines(ooxLatentText)
		ooxCompatNames = splitLines(ooxCompatText)
		ooxBuiltinTable = splitLines(ooxTableStylesText)
	})
}

// ooxFieldTypeOK checks the type of a DrawingML field: a lowercase start, then
// letters, then optional digits, as in slidenum, datetime1 or datetimeFigureOut.
// A word in capitals (a planted name, for example) is refused.
func ooxFieldTypeOK(s string) bool {
	if s == "" || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	i := 1
	for i < len(s) && ooxLetter(s[i]) {
		i++
	}
	return i == len(s) || ooxDigits(s[i:])
}

// ooxNumberOK reports a decimal number or the NaN that SmartArt rules hold.
func ooxNumberOK(s string) bool {
	switch s {
	case "NaN", "INF", "-INF":
		return true
	}
	// VML writes a fixed-point number with the suffix f (a crop of -65520f, for
	// example); the number before the suffix is an ordinary decimal.
	if strings.HasSuffix(s, "f") {
		return ooxDecimalOK(strings.TrimSuffix(s, "f"))
	}
	return ooxDecimalOK(s)
}

// ooxCharsetOK checks a character set or encoding name: lowercase letters,
// digits and hyphens, starting with a letter, as in windows-1252 or big5.
func ooxCharsetOK(s string) bool {
	if s == "" || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// ooxAnimNameOK checks the name of an animated property: a lowercase letter,
// then letters, dots or underscores, as in style.visibility or ppt_x.
func ooxAnimNameOK(s string) bool {
	if s == "" || len(s) > 64 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '_') {
			return false
		}
	}
	return true
}

// ooxLayoutNameOK checks a SmartArt presentation name or a smart tag name, as in
// node1, Name0 or country-region: a letter, then letters, digits and hyphens,
// with at least one lowercase letter. A word in capitals is refused.
func ooxLayoutNameOK(s string) bool {
	if s == "" || len(s) > 40 || !ooxLetter(s[0]) {
		return false
	}
	lower := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(ooxLetter(c) || c >= '0' && c <= '9' || c == '-') {
			return false
		}
		if c >= 'a' && c <= 'z' {
			lower = true
		}
	}
	return lower
}

func ooxLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// ooxCompatNameOK reports a compatibility setting name the cleaner knows.
func ooxCompatNameOK(s string) bool {
	ooxKindLists()
	return inSorted(ooxCompatNames, s)
}

// ooxLatentNameOK reports a latent style name the corpus uses, such as Normal
// or heading 1.
func ooxLatentNameOK(s string) bool {
	ooxKindLists()
	return inSorted(ooxLatentNames, s)
}

// ooxTableStyleOK reports a table style GUID: one of Office's built-in table
// styles, or one defined in a tableStyles part of the package.
func ooxTableStyleOK(s string, custom map[string]bool) bool {
	ooxKindLists()
	return inSorted(ooxBuiltinTable, s) || custom[s]
}

// ooxHandleOK checks the coordinate and handle lists of VML: groups separated by
// ";", items separated by ",". An item is a number, a formula reference (@n), a
// handle reference (#n) or one of the position words VML uses.
func ooxHandleOK(s string) bool {
	if s == "" || len(s) > 240 {
		return false
	}
	for _, group := range strings.Split(s, ";") {
		if group == "" {
			return false
		}
		for _, item := range strings.Split(group, ",") {
			if !ooxHandleItemOK(item) {
				return false
			}
		}
	}
	return true
}

func ooxHandleItemOK(item string) bool {
	switch item {
	case "topLeft", "center", "bottomRight", "xrange", "yrange":
		return true
	}
	if item == "" {
		return false
	}
	if item[0] == '#' || item[0] == '@' {
		item = item[1:]
	}
	return ooxSignedInt(item)
}

// ooxQuotedFontOK checks a quoted font name in a CSS declaration: letters,
// digits, spaces and hyphens only.
func ooxQuotedFontOK(v string) bool {
	if len(v) < 3 || v[0] != '"' || v[len(v)-1] != '"' {
		return false
	}
	for i := 1; i < len(v)-1; i++ {
		c := v[i]
		if !(ooxLetter(c) || c >= '0' && c <= '9' || c == ' ' || c == '-') {
			return false
		}
	}
	return true
}

// ooxSystemColorOK reports a system colour name that VML and Office write with a
// tint, such as infoBackground [80].
func ooxSystemColorOK(s string) bool {
	switch s {
	case "activeBorder", "activeCaption", "appWorkspace", "background", "buttonFace", "buttonHighlight",
		"buttonShadow", "buttonText", "captionText", "graytext", "highlight", "highlightText",
		"inactiveBorder", "inactiveCaption", "infoBackground", "infoText", "menu", "menuText",
		"scrollbar", "window", "windowFrame", "windowText",
		"none", "black", "white", "red", "green", "blue", "yellow", "silver", "gray", "grey", "navy", "teal",
		"maroon", "olive", "purple", "aqua", "fuchsia", "lime", "orange":
		return true
	}
	return false
}

// buildTableStyleIDs collects the table style ids that the tableStyles parts of
// the package define. A table style reference may name one of them.
func buildTableStyleIDs(j *job, pkg *ooxPackage, maxNodes int) (map[string]bool, error) {
	out := map[string]bool{}
	for name, part := range pkg.parts {
		if !strings.HasSuffix(name, "tableStyles.xml") {
			continue
		}
		root, _, err := parseXMLSafe(j, part.data, maxNodes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		root.walk(func(e *xmlNode) {
			if e.local == "tblStyle" {
				if id, ok := e.attr("", "styleId"); ok {
					out[id] = true
				}
			}
		})
	}
	return out, nil
}

// ooxActionOK checks a hyperlink action: ppaction:// followed by lowercase words,
// such as ppaction://media or ppaction://hlinkshowjump?jump=nextslide.
func ooxActionOK(s string) bool {
	const prefix = "ppaction://"
	if !strings.HasPrefix(s, prefix) || len(s) > 160 {
		return false
	}
	for i := len(prefix); i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '?' || c == '=' || c == '&' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// ooxIgnorableKept keeps the prefixes of an mc:Ignorable list that the part
// declares for a known namespace, in their order.
func ooxIgnorableKept(list string, declared map[string]bool) string {
	var keep []string
	for _, p := range strings.Fields(list) {
		if declared[p] {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, " ")
}

// ooxFormTextOK checks the format of a text input form field: one of the four
// formats Word offers.
func ooxFormTextOK(s string) bool {
	switch s {
	case "Uppercase", "Lowercase", "First capital", "Title case":
		return true
	}
	return false
}
