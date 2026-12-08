package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/golden")

// call runs scruff like the shell would and returns stdout, stderr, status.
func call(t *testing.T, stdin string, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, strings.NewReader(stdin), &out, &errb)
	return out.String(), errb.String(), code
}

func errorLines(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("examples/app.log")
	if err != nil {
		t.Fatal(err)
	}
	var keep []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, "ERROR") {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n") + "\n"
}

// golden compares got with testdata/golden/name; go test -update rewrites it.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if *update {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update once)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from the golden file; run go test -update and review the diff\n--- got:\n%s", name, got)
	}
}

func TestGoldenFormats(t *testing.T) {
	in := errorLines(t)
	for _, c := range []struct {
		name string
		args []string
	}{
		{"errors.txt", nil},
		{"errors.l.txt", []string{"-l"}},
		{"errors.csv", []string{"-csv"}},
		{"errors.jsonl", []string{"-json"}},
		{"errors.card.txt", []string{"-card"}},
		{"errors.at5m.txt", []string{"-at", "5m", "-l"}},
	} {
		out, _, code := call(t, in, c.args...)
		if code != 0 {
			t.Errorf("%s: exit %d", c.name, code)
		}
		golden(t, c.name, out)
	}
	out, errText, code := call(t, "", "-card", "examples/noise.log")
	if code != 1 {
		t.Errorf("noise -card: exit %d", code)
	}
	golden(t, "noise.card.txt", out)
	if strings.Contains(errText, "no clock found") {
		t.Errorf("the reading view says it; stderr must not repeat it: %q", errText)
	}
}

func TestPlainOutputIsThePeriod(t *testing.T) {
	out, _, code := call(t, errorLines(t))
	if code != 0 || out != "300.0001\n" {
		t.Errorf("got %q exit %d, want the period in seconds", out, code)
	}
}

func TestNoClockGoesToStderr(t *testing.T) {
	out, errText, code := call(t, "", "examples/noise.log")
	if code != 1 || out != "" {
		t.Errorf("stdout %q exit %d: want nothing and exit 1", out, code)
	}
	if !strings.HasPrefix(errText, "scruff: no clock found; a sharp tick behind") {
		t.Errorf("stderr: %q", errText)
	}
}

func TestJSONRecords(t *testing.T) {
	out, _, _ := call(t, "", "-json", "examples/app.log")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("want two JSON lines (the loop and the cron job), got %d", len(lines))
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, `{"period_seconds":`) {
			t.Errorf("the key must come first: %.60s", l)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		if m["status"] != "clock" || m["source"] != "input" || m["query"] != "examples/app.log" {
			t.Errorf("status/source/query: %v %v %v", m["status"], m["source"], m["query"])
		}
	}
	out, _, code := call(t, "", "-json", "examples/noise.log")
	var m map[string]any
	json.Unmarshal([]byte(out), &m)
	if code != 1 || m["status"] != "no_clock" || m["period_seconds"] != nil || m["detectable_sharp_fraction"] == nil {
		t.Errorf("no clock in -json: exit %d, %v", code, m)
	}
	out, _, code = call(t, "", "-json", "examples/too_few.log")
	json.Unmarshal([]byte(out), &m)
	if code != 1 || m["status"] != "unusable" || !strings.Contains(m["reason"].(string), "only 12 timestamps") {
		t.Errorf("unusable in -json: exit %d, %v", code, m)
	}
}

func TestCheckOnePeriod(t *testing.T) {
	in := errorLines(t)
	if out, _, code := call(t, in, "-at", "300"); code != 0 || out != "300.0001\n" {
		t.Errorf("-at 300 on the cron errors: %q exit %d", out, code)
	}
	// 7 minutes is not in the input: no clock, exit 1, reason on stderr.
	out, errText, code := call(t, in, "-at", "7m")
	if code != 1 || out != "" || !strings.Contains(errText, "no clock at 7 min") {
		t.Errorf("-at 7m: %q %q exit %d", out, errText, code)
	}
	// The loop takes 90.4 s; "90s" is too far off to be the same period over a day.
	b, _ := os.ReadFile("examples/app.log")
	var loop []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, "cache refresh") {
			loop = append(loop, l)
		}
	}
	if _, _, code := call(t, strings.Join(loop, "\n"), "-at", "90s"); code != 1 {
		t.Errorf("-at 90s on a 90.4 s loop: exit %d, want 1", code)
	}
	if out, _, code := call(t, strings.Join(loop, "\n"), "-at", "90.4s"); code != 0 || !strings.HasPrefix(out, "90.40") {
		t.Errorf("-at 90.4s: %q exit %d", out, code)
	}
}

// Days from a sibling tool: the first column, or the "date" field of a
// JSON line. A weekday-only series has a weekly rhythm.
func TestDatesFromSiblings(t *testing.T) {
	var tsv, jsonl strings.Builder
	for day := 0; day < 400; day++ {
		if wd := (day + 3) % 7; wd == 5 || wd == 6 { // 2026-01-01 is a Thursday
			continue
		}
		date := addDays("2026-01-01", day)
		tsv.WriteString(date + "\t2.44\n")
		jsonl.WriteString(`{"date":"` + date + `","rate":"2.44","fetched_at":"2026-12-08T10:00:00Z","source":"ECB"}` + "\n")
	}
	for name, in := range map[string]string{"tsv": tsv.String(), "json": jsonl.String()} {
		out, errText, code := call(t, in, "-json", "-1")
		var m map[string]any
		json.Unmarshal([]byte(out), &m)
		if code != 0 || m["round_period_seconds"] != 604800.0 || m["resolution_seconds"] != 86400.0 {
			t.Errorf("%s: exit %d, round %v, resolution %v, stderr %q", name, code, m["round_period_seconds"], m["resolution_seconds"], errText)
		}
	}
}

func addDays(start string, n int) string {
	t0, _ := time.Parse("2006-01-02", start)
	return t0.AddDate(0, 0, n).Format("2006-01-02")
}

func TestUsageAndExitCodes(t *testing.T) {
	cases := []struct {
		args []string
		in   string
		want int
		err  string
	}{
		{[]string{"-nosuchflag"}, "", 2, "scruff: flag provided but not defined: -nosuchflag\nusage: scruff"},
		{[]string{"-l", "-json"}, "1\n", 2, "scruff: use only one of"},
		{[]string{"-at", "soon"}, "1\n", 2, `scruff: -at "soon"`},
		{[]string{"no-such-file.log"}, "", 2, "scruff: open no-such-file.log"},
		{nil, "", 1, "scruff: no answer: no timestamps found"},
		{nil, "1796108411\n1796108412\n", 1, "scruff: no answer: only 2 timestamps"},
		{[]string{"examples/too_few.log"}, "", 1, "scruff: no answer: only 12"},
	}
	for _, c := range cases {
		_, errText, code := call(t, c.in, c.args...)
		if code != c.want || !strings.HasPrefix(errText, c.err) {
			t.Errorf("%v: exit %d, stderr %q; want %d, %q", c.args, code, errText, c.want, c.err)
		}
	}
	if _, errText, code := call(t, "", "-h"); code != 0 || !strings.HasPrefix(errText, "scruff - find the clocks") {
		t.Errorf("-h: exit %d, %.40q", code, errText)
	}
	if out, _, _ := call(t, "", "-version"); out != "scruff "+version+"\n" {
		t.Errorf("-version: %q", out)
	}
	if out, _, _ := call(t, "", "-man"); !strings.HasPrefix(out, ".TH SCRUFF 1") {
		t.Errorf("-man: %.30q", out)
	}
}

func TestSkippedLinesAreCounted(t *testing.T) {
	in := errorLines(t) + "\tat com.example.Export(Export.java:42)\nCaused by: java.net.ConnectException\n"
	_, errText, _ := call(t, in)
	if !strings.Contains(errText, "scruff: 2 of 690 lines had no timestamp") {
		t.Errorf("stderr: %q", errText)
	}
	if _, errText, _ := call(t, in, "-q"); errText != "" {
		t.Errorf("-q: %q", errText)
	}
}

// A JSON line whose only timestamp is fetched_at (when a tool asked its
// source) has no event time: it is skipped, never read as one.
func TestFetchedAtIsNotAnEventTime(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 50; i++ {
		b.WriteString(`{"lei":"529900L7063ZMCEXTV48","fetched_at":"2026-12-08T10:00:` + fmt.Sprintf("%02d", i) + `Z","source":"GLEIF"}` + "\n")
	}
	out, errText, code := call(t, b.String())
	if code != 1 || out != "" || !strings.Contains(errText, "no timestamps found") {
		t.Errorf("exit %d, %q, %q", code, out, errText)
	}
}
