package clean

import (
	_ "embed"
	"sort"
	"strings"
	"sync"
)

// Name lists for the OOXML rules. The token list is extracted from
// LibreOffice's OOXML importer by scripts/gates/ooxml_tokens.py (names only,
// sorted). The observed lists are learned from real files by
// scripts/gates/ooxml_observed.py (names in at least two files, sorted). A
// name is allowed when it is in either list. Each list is one sorted blob,
// searched by binary search; there is no map literal.

//go:embed ooxml_tokens.txt
var ooxTokensText string

//go:embed ooxml_observed_elems.txt
var ooxObservedElemsText string

//go:embed ooxml_observed_attrs.txt
var ooxObservedAttrsText string

var (
	ooxNamesOnce  sync.Once
	ooxTokens     []string
	ooxElems      []string
	ooxAttrsNames []string
)

func ooxSplitNames() {
	ooxNamesOnce.Do(func() {
		ooxTokens = splitLines(ooxTokensText)
		ooxElems = splitLines(ooxObservedElemsText)
		ooxAttrsNames = splitLines(ooxObservedAttrsText)
	})
}

// splitLines returns the non-empty lines of a sorted list.
func splitLines(s string) []string {
	return strings.Split(strings.TrimSpace(s), "\n")
}

// inSorted reports whether name is one of the sorted list.
func inSorted(list []string, name string) bool {
	i := sort.SearchStrings(list, name)
	return i < len(list) && list[i] == name
}

// ooxElementListed reports whether an element local name is allowed: in the
// token list or observed in real files.
func ooxElementListed(name string) bool {
	ooxSplitNames()
	return inSorted(ooxTokens, name) || inSorted(ooxElems, name)
}

// ooxAttributeListed reports whether an attribute local name is allowed: in the
// token list or observed in real files.
func ooxAttributeListed(name string) bool {
	ooxSplitNames()
	return inSorted(ooxTokens, name) || inSorted(ooxAttrsNames, name)
}

// ooxTokenListed reports whether a value part is an enumeration token.
func ooxTokenListed(part string) bool {
	ooxSplitNames()
	return inSorted(ooxTokens, part) || inSorted(ooxElems, part) || inSorted(ooxAttrsNames, part)
}
