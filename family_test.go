package main

import (
	"regexp"
	"strings"
	"testing"
)

// family_test.go goes with family.go and is the same in every tool of the family.
func TestPipeKinds(t *testing.T) {
	for in, want := range map[string]string{
		"DE000A2YN6Y5":         kindISIN,
		"de000a2yn6y5":         kindISIN,
		"DE000A2YN6Y4":         "",
		"529900L7063ZMCEXTV48": kindLEI,
		"529900L7063ZMCEXTV49": "",
		"ba-14e84e4bad4f539c":  kindNotice,
		"2026-12-06":           kindDate,
		"branicks.com":         kindDomain,
		"ir.example-ag.de":     kindDomain,
		"10.0.0.1":             "",
		"Bayer AG":             "",
		"S.A.":                 "",
		"final-terms.pdf":      kindDomain, // a file name has the form of a domain; tools that take files check for the file first
	} {
		if got := idKind(in); got != want {
			t.Errorf("idKind(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPipeJSON(t *testing.T) {
	cases := []struct {
		line, want string
		isJSON     bool
	}{
		{`{"lei":"529900L7063ZMCEXTV48","isin":"DE000A2YN6Y5"}`, "DE000A2YN6Y5", true},
		{`{"lei":"529900L7063ZMCEXTV48","isin":""}`, "529900L7063ZMCEXTV48", true},
		{`{"hostname":"a.b.de"}`, "", true},
		{`{not json`, "", true},
		{"DE000A2YN6Y5\t2026-01-01", "", false},
	}
	for _, c := range cases {
		got, isJSON := jsonID(c.line, "isin", "lei")
		if got != c.want || isJSON != c.isJSON {
			t.Errorf("jsonID(%q) = %q, %v; want %q, %v", c.line, got, isJSON, c.want, c.isJSON)
		}
	}
}

// The terminal table: colour never changes the layout, wide characters line up.
func TestHouseTable(t *testing.T) {
	rows := [][]string{{"DE000A2YN6Y5", "ok", "Frener AG"}, {"529900L7063ZMCEXTV48", "CHECK", "バイエル"}}
	paint := func(_, col int, s string) string {
		if s == "CHECK" {
			return "\x1b[33m" + s + "\x1b[0m"
		}
		return s
	}
	var plain, color strings.Builder
	houseTable(&plain, []string{"id", "status", "name"}, rows, false, paint, "2 rows · source: test")
	houseTable(&color, []string{"id", "status", "name"}, rows, true, paint, "2 rows · source: test")
	if got := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(color.String(), ""); got != plain.String() {
		t.Errorf("colour changes the layout:\n%s\n%s", got, plain.String())
	}
	want := "\n ───────────────────────────────────────\n" +
		" ID                    STATUS  NAME\n" +
		" DE000A2YN6Y5          ok      Frener AG\n" +
		" 529900L7063ZMCEXTV48  CHECK   バイエル\n" +
		" ───────────────────────────────────────\n" +
		" 2 rows · source: test\n\n"
	if plain.String() != want {
		t.Errorf("table:\n%q\nwant\n%q", plain.String(), want)
	}
	if !strings.Contains(color.String(), "\x1b[36mDE000A2YN6Y5") {
		t.Errorf("identifier not cyan: %q", color.String())
	}
	if houseCut("Württembergische Lebensversicherung", 12) != "Württemberg…" {
		t.Errorf("houseCut: %q", houseCut("Württembergische Lebensversicherung", 12))
	}
}
