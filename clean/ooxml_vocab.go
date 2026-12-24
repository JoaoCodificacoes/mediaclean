package clean

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
)

// The name and value rules. The element rule refuses a file that has an element
// of a known namespace whose name is in neither name list. The attribute rule
// is in ooxAttrAllowed. The reviewed text table gives one decision per
// (element, attribute) pair whose values are free text in real files.

//go:embed ooxml_text_review.txt
var ooxTextReviewText string

var (
	reviewOnce   sync.Once
	reviewMap    map[string]string // "element attribute" -> kept, neutralised, removed
	reviewReason map[string]string // "element attribute" -> the reason in the table
)

// ooxReview returns the reviewed decision for an attribute, or "".
func ooxReview(element, attribute string) string {
	ooxReviewLoad()
	return reviewMap[element+" "+attribute]
}

// ooxReviewReason returns the reason the reviewed text table gives for a pair.
func ooxReviewReason(element, attribute string) string {
	ooxReviewLoad()
	return reviewReason[element+" "+attribute]
}

// ooxReviewLoad reads the reviewed text table once.
func ooxReviewLoad() {
	reviewOnce.Do(func() {
		reviewMap = map[string]string{}
		reviewReason = map[string]string{}
		for _, line := range strings.Split(ooxTextReviewText, "\n") {
			f := strings.Split(line, "\t")
			if len(f) < 3 || f[0] == "element" {
				continue
			}
			reviewMap[f[0]+" "+f[1]] = f[2]
			if len(f) > 3 {
				reviewReason[f[0]+" "+f[1]] = f[3]
			}
		}
	})
}

// vocabularyStep refuses an element of a known namespace that no name list
// has. It runs after the removal rules, so a removed element never refuses.
func vocabularyStep(root *xmlNode, _ *ooxTally) error {
	var bad string
	root.walk(func(e *xmlNode) {
		if bad != "" || e.space == "" || !ooxKnownNS[e.space] {
			return
		}
		if !ooxElementListed(e.local) {
			bad = e.local
		}
	})
	if bad != "" {
		return fmt.Errorf("%w: element %s is not in the OOXML name lists", ErrUnsupported, bad)
	}
	return nil
}

// ooxFingerprintAttr names attributes that carry a random or per-machine
// identifier nothing in the document needs (xr:uid, creationId, docId). They
// are dropped, not renumbered. paraId and durableId are renumbered instead,
// because comments refer to them.
var ooxFingerprintAttr = map[string]bool{"uid": true, "creationId": true, "docId": true}

// ooxAttrAllowed reports whether an attribute stays, and the reason when it
// does not. A name must be in the lists; then the value must pass the grammar,
// or the reviewed table must keep the pair.
func ooxAttrAllowed(e *xmlNode, a xmlAttr, declared map[string]bool) (bool, string) {
	if ooxFingerprintAttr[a.local] {
		return false, "identifier that fingerprints the file"
	}
	if !ooxAttributeListed(a.local) {
		return false, "attribute name not in the OOXML name lists"
	}
	// A relationship reference is any XML name: the package may use ids such as
	// "anysvml". checkRelRefs confirms that the output keeps the target.
	if a.space == nsRel && ooxXMLNameOK(a.value) {
		return true, ""
	}
	decision := ooxReview(e.local, a.local)
	if decision == "removed" {
		return false, "reviewed: removed"
	}
	if decision == "neutralised" {
		return true, ""
	}
	// A typed value must satisfy its kind; free text is kept and listed.
	t := ooxTypeOf(e, a, ooxReviewReason(e.local, a.local))
	if t != tyFree {
		if ooxTypeOK(t, a.value) || ooxReplaceable(t) {
			return true, ""
		}
		return false, "value not in its kind"
	}
	if decision == "kept" {
		return true, "kept free text"
	}
	if ooxValueOK(a.local, a.value, declared) {
		return true, ""
	}
	return false, "value not in the grammar"
}

// ooxXMLNameOK reports whether s is an XML name: a letter or underscore, then
// letters, digits, '-', '.' or '_'.
func ooxXMLNameOK(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
		if i == 0 && !letter {
			return false
		}
		if !letter && !(c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}
