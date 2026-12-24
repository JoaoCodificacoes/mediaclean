package clean

import "testing"

// A namespace prefix counts as used only when it is written as a whole name: the
// q of an unused declaration must not be found in "Q:" or "faq:" in the text.
func TestPrefixUsedWholeNames(t *testing.T) {
	cases := []struct {
		text, prefix string
		want         bool
	}{
		{"of:=SUM(A1)", "of", true},
		{"see q:x in the formula", "q", true},
		{"Q: is a letter", "q", false},
		{"faq: text", "q", false},
		{"CANARY7731", "q", false},
		{"", "of", false},
	}
	for _, c := range cases {
		if got := prefixUsed(c.text, c.prefix); got != c.want {
			t.Errorf("prefixUsed(%q, %q) = %v, want %v", c.text, c.prefix, got, c.want)
		}
	}
}
