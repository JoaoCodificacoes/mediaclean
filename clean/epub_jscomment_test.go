package clean

import "testing"

// TestStripJSComments checks the comment lexer on the cases that decide whether
// a slash is a comment: inside strings and templates, in regular expressions,
// after an operand (a division), and an unterminated block comment.
func TestStripJSComments(t *testing.T) {
	cases := []struct {
		name, in, want string
		removed        int
	}{
		{"line comment", "a = 1; // " + canary + "\nb = 2;", "a = 1; \nb = 2;", 1},
		{"block comment", "a /* " + canary + " */ = 1;", "a   = 1;", 1},
		{"double quoted string kept", `s = "// not a comment"; // gone`, `s = "// not a comment"; `, 1},
		{"single quoted string kept", `s = '/* not */'; /* gone */`, `s = '/* not */';  `, 1},
		{"template kept", "s = `// tpl " + canary + "`;", "s = `// tpl " + canary + "`;", 0},
		{"escaped quote kept", `s = "a\"//b"; // c`, `s = "a\"//b"; `, 1},
		{"regex kept", `r = /\/\/ re/.test(s); // gone`, `r = /\/\/ re/.test(s); `, 1},
		{"class in regex kept", `r = /[/]x/; // gone`, `r = /[/]x/; `, 1},
		{"division kept", "q = a / b / c; // gone", "q = a / b / c; ", 1},
		{"unterminated block", "x = 1; /* " + canary, "x = 1;  ", 1},
	}
	for _, c := range cases {
		out, n := stripJSComments([]byte(c.in))
		if string(out) != c.want || n != c.removed {
			t.Errorf("%s: got %q (%d removed), want %q (%d)", c.name, out, n, c.want, c.removed)
		}
	}
}
