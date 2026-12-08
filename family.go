package main

// family.go is the same file in every tool of the family (terms, lei,
// accrued, trail, bundscan, certwatch, hlm ...). It holds what the tools
// must agree on so that the output of one can be piped into the next and
// all of them answer alike: how an identifier is recognised by its form,
// how it is taken from a JSON Lines record, how a note and a wrong flag are
// reported. Change it in all tools at once or not at all.

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Kinds of identifier passed between the tools.
const (
	kindISIN   = "isin"   // ISO 6166, check digit verified
	kindLEI    = "lei"    // ISO 17442, check digits verified
	kindNotice = "notice" // Bundesanzeiger notice as bundscan names it: ba- and 16 hex digits
	kindDomain = "domain" // a DNS name such as branicks.com
	kindDate   = "date"   // yyyy-mm-dd, e.g. the day of a report
)

// idKind names the kind of identifier s is, or "" for anything else (a
// name, a phrase, a file). Check digits decide, so a twelve-letter word is
// never taken for an ISIN.
func idKind(s string) string {
	s = strings.TrimSpace(s)
	up := strings.ToUpper(s)
	switch {
	case pipeISIN(up):
		return kindISIN
	case pipeLEI(up):
		return kindLEI
	case pipeNotice(strings.ToLower(s)):
		return kindNotice
	case pipeDate(s):
		return kindDate
	case pipeDomain(strings.ToLower(s)):
		return kindDomain
	}
	return ""
}

// kindName is the kind as a note on stderr says it.
func kindName(k string) string {
	switch k {
	case kindISIN:
		return "an ISIN"
	case kindLEI:
		return "an LEI"
	case kindNotice:
		return "a Bundesanzeiger notice ID"
	case kindDomain:
		return "a domain"
	case kindDate:
		return "a date"
	}
	return "not an identifier"
}

// noteTo gives a function that writes one note "<tool>: <text>" to w, the
// way every line on stderr starts; with quiet it writes nothing.
func noteTo(w io.Writer, tool string, quiet bool) func(string) {
	return func(text string) {
		if !quiet {
			fmt.Fprintf(w, "%s: %s\n", tool, text)
		}
	}
}

// jsonID takes the identifier from one line of -json output (JSON Lines):
// the value of the first of keys that holds a non-empty string. isJSON
// reports whether the line was a JSON object at all; a JSON object without
// any of the keys gives "" and true, so the caller can say it skipped it.
func jsonID(line string, keys ...string) (id string, isJSON bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") {
		return "", false
	}
	var m map[string]any
	if json.Unmarshal([]byte(line), &m) != nil {
		return "", true
	}
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s), true
		}
	}
	return "", true
}

// pipeISIN: two letters, nine letters or digits, one check digit (Luhn over
// the digits, letters counting as 10 to 35).
func pipeISIN(s string) bool {
	if len(s) != 12 || s[0] < 'A' || s[0] > 'Z' || s[1] < 'A' || s[1] > 'Z' || s[11] < '0' || s[11] > '9' {
		return false
	}
	var digits []int
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			digits = append(digits, int(c-'0'))
		case c >= 'A' && c <= 'Z':
			v := int(c-'A') + 10
			digits = append(digits, v/10, v%10)
		default:
			return false
		}
	}
	sum := 0
	for i := len(digits) - 1; i >= 0; i-- {
		d := digits[i]
		if (len(digits)-1-i)%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// pipeLEI: 20 characters A-Z 0-9, the whole number mod 97 is 1.
func pipeLEI(s string) bool {
	if len(s) != 20 {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			n = (n*10 + int(c-'0')) % 97
		case c >= 'A' && c <= 'Z':
			n = (n*100 + int(c-'A') + 10) % 97
		default:
			return false
		}
	}
	return n == 1
}

func pipeNotice(s string) bool {
	if len(s) != 19 || !strings.HasPrefix(s, "ba-") {
		return false
	}
	for _, c := range s[3:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func pipeDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// pipeDomain: at least two labels of letters, digits and inner hyphens, the
// last one not all digits (that would be an IP address).
func pipeDomain(s string) bool {
	s = strings.TrimSuffix(s, ".")
	labels := strings.Split(s, ".")
	if len(s) > 253 || len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range l {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	tld := labels[len(labels)-1]
	return len(tld) >= 2 && strings.Trim(tld, "0123456789") != ""
}

// flagReport makes fs answer the family way: -h prints help; a wrong flag
// prints "<tool>: <error>" and the one usage line, never the whole help.
// The callers keep their usual check: flag.ErrHelp gives exit 0, any other
// error exit 2.
func flagReport(fs *flag.FlagSet, stderr io.Writer, usageLine string, help func()) {
	msg := &strings.Builder{}
	fs.SetOutput(msg)
	fs.Usage = func() {
		if msg.Len() == 0 {
			help()
			return
		}
		tool, _, _ := strings.Cut(filepath.Base(fs.Name()), " ")
		fmt.Fprintf(stderr, "%s: %s\n%s\n", tool, strings.TrimSpace(msg.String()), usageLine)
		msg.Reset()
	}
}

// houseTable shows rows to a person at a terminal, in the one look of the
// family: a blank line, a dim rule, the column heads dim and in capitals,
// the rows with the identifier (first column) in cyan, the rule again, a
// dim footer, a blank line. paint may colour other cells (nil: none);
// colour never changes the layout. Piped output never comes here: it stays
// tab separated, without heads.
func houseTable(w io.Writer, heads []string, rows [][]string, color bool, paint func(row, col int, cell string) string, footer string) {
	c := func(code, t string) string {
		if !color || t == "" {
			return t
		}
		return "\x1b[" + code + "m" + t + "\x1b[0m"
	}
	width := make([]int, len(heads))
	for i, h := range heads {
		width[i] = houseWidth(h)
	}
	for _, r := range rows {
		for i := 0; i < len(r) && i < len(width); i++ {
			width[i] = max(width[i], houseWidth(r[i]))
		}
	}
	total := 2 * (len(width) - 1)
	for _, n := range width {
		total += n
	}
	rule := c("2", strings.Repeat("─", total))
	line := func(cells []string, style func(i int, s string) string) {
		var b strings.Builder
		for i := range width {
			s := ""
			if i < len(cells) {
				s = cells[i]
			}
			pad := strings.Repeat(" ", width[i]-houseWidth(s))
			if i > 0 {
				b.WriteString("  ")
			}
			b.WriteString(style(i, s))
			if i < len(width)-1 {
				b.WriteString(pad)
			}
		}
		fmt.Fprintf(w, " %s\n", strings.TrimRight(b.String(), " "))
	}
	up := make([]string, len(heads))
	for i, h := range heads {
		up[i] = strings.ToUpper(h)
	}
	fmt.Fprintf(w, "\n %s\n", rule)
	line(up, func(_ int, s string) string { return c("2", s) })
	for k, r := range rows {
		line(r, func(i int, s string) string {
			switch {
			case s == "":
				return s
			case i == 0:
				return c("36", s)
			case paint != nil && color:
				return paint(k, i, s)
			}
			return s
		})
	}
	fmt.Fprintf(w, " %s\n", rule)
	if footer != "" {
		fmt.Fprintf(w, " %s\n", c("2", footer))
	}
	fmt.Fprintln(w)
}

// houseWidth is the width of s on a terminal: colour codes take none, East
// Asian wide characters two columns.
func houseWidth(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if j := strings.IndexByte(s[i:], 'm'); j > 0 {
				i += j + 1
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
			unicode.Is(unicode.Hangul, r) || r >= 0xFF01 && r <= 0xFF60:
			n += 2
		default:
			n++
		}
	}
	return n
}

// houseCut shortens s to n terminal columns, the last one an ellipsis.
func houseCut(s string, n int) string {
	if houseWidth(s) <= n || n < 1 {
		return s
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := houseWidth(string(r))
		if w+rw > n-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}

// houseColor: colours on when asked (-color) or at a terminal, and never
// when NO_COLOR is set or TERM is dumb (https://no-color.org).
func houseColor(force, terminal bool) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return force || terminal
}
