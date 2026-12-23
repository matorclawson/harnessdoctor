//go:build ignore

// Generates rust/crates/census/src/unicode.rs: go run rust/tools/unicode.go FILE

package main

import (
	"fmt"
	"os"
	"strings"
	"unicode"
)

func ranges(name string, f func(rune) bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "const %s: &[(u32, u32)] = &[\n", name)
	start := rune(-1)
	for r := rune(0); r <= unicode.MaxRune+1; r++ {
		in := r <= unicode.MaxRune && f(r)
		if in && start < 0 {
			start = r
		} else if !in && start >= 0 {
			fmt.Fprintf(&b, "    (0x%X, 0x%X),\n", start, r-1)
			start = -1
		}
	}
	b.WriteString("];\n\n")
	return b.String()
}

func main() {
	out := "//! Unicode categories as Go's `unicode` package has them (generated: the ranges\n//! of letters, decimal digits and format characters), which Rust's standard\n//! library cannot tell apart. Version " + unicode.Version + ".\n\n"
	out += ranges("LETTER", unicode.IsLetter) + ranges("DIGIT", unicode.IsDigit) + ranges("FORMAT", func(r rune) bool { return unicode.Is(unicode.Cf, r) })
	out += `fn within(table: &[(u32, u32)], c: char) -> bool {
    let c = c as u32;
    table
        .binary_search_by(|&(lo, hi)| {
            if c < lo {
                std::cmp::Ordering::Greater
            } else if c > hi {
                std::cmp::Ordering::Less
            } else {
                std::cmp::Ordering::Equal
            }
        })
        .is_ok()
}

/// ` + "`unicode.IsLetter`" + `.
pub(crate) fn is_letter(c: char) -> bool {
    within(LETTER, c)
}

/// ` + "`unicode.IsDigit`" + `: decimal digits.
pub(crate) fn is_digit(c: char) -> bool {
    within(DIGIT, c)
}

/// Category Cf.
pub(crate) fn is_format(c: char) -> bool {
    within(FORMAT, c)
}
`
	os.WriteFile(os.Args[1], []byte(out), 0644)
}
