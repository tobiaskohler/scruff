package main

import (
	"bytes"
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

// --- small pieces ---

func TestParseFormats(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		line string
		unit string
		sec  int64
		nsec int64
	}{
		{"2026-11-30T00:02:07.123+01:00 ERROR export failed", "auto", 1795993327, 123000000},
		{"2026-11-30 00:02:07,5 something", "auto", 1795996927, 500000000}, // no zone: UTC here
		{"2026-11-30 00:02:07.123456+0100 kernel: log show style", "auto", 1795993327, 123456000},
		{`198.51.100.7 - - [01/Dec/2026:08:00:11 +0100] "GET / HTTP/1.1" 200 5`, "auto", 1796108411, 0},
		{"Dec  1 08:00:11 host cron[311]: (root) CMD (run-parts)", "auto", 1796112011, 0},
		{`{"level":"error","ts":1796108411.25,"msg":"boom"}`, "auto", 1796108411, 250000000},
		{"1796108411", "auto", 1796108411, 0},
		{"1796108411123", "auto", 1796108411, 123000000},
		{"1796108411123456789", "auto", 1796108411, 123456789},
		{"537721716.129068 photon", "auto", 537721716, 129068000},
		{"1500 widgets", "ms", 1, 500000000},
	}
	for _, c := range cases {
		ev, err := readEvents([]io.Reader{strings.NewReader(c.line + "\n")}, c.unit, true, now)
		if err != nil || len(ev.T) != 1 {
			t.Fatalf("%q: not parsed (%v)", c.line, err)
		}
		if ev.Sec0 != c.sec || ev.Nsec0 != c.nsec {
			t.Errorf("%q: got %d.%09d, want %d.%09d", c.line, ev.Sec0, ev.Nsec0, c.sec, c.nsec)
		}
	}
	ev, _ := readEvents([]io.Reader{strings.NewReader("no time here\n\tat com.example.Foo(Foo.java:12)\n")}, "auto", true, now)
	if len(ev.T) != 0 || ev.Skipped != 2 {
		t.Errorf("lines without a timestamp must be skipped, got %d events, %d skipped", len(ev.T), ev.Skipped)
	}
}

func TestFFTAgainstDefinition(t *testing.T) {
	const n = 64
	re := make([]float64, n)
	im := make([]float64, n)
	x := make([]float64, n)
	for i := range x {
		x[i] = math.Sin(float64(i)*0.7) + 0.3*float64(i%5)
		re[i] = x[i]
	}
	fft(re, im)
	for k := 0; k < n; k++ {
		var sr, si float64
		for i, v := range x {
			s, c := math.Sincos(-2 * math.Pi * float64(k*i) / n)
			sr += v * c
			si += v * s
		}
		if math.Abs(sr-re[k]) > 1e-9 || math.Abs(si-im[k]) > 1e-9 {
			t.Fatalf("bin %d: fft %g%+gi, definition %g%+gi", k, re[k], im[k], sr, si)
		}
	}
}

func TestTailProbability(t *testing.T) {
	if got := lnQ(1, 5); math.Abs(got+5) > 1e-12 {
		t.Errorf("lnQ(1,5) = %g, want -5", got)
	}
	// Gamma(2,1): Q(x) = e^-x (1+x)
	if got, want := lnQ(2, 3), -3+math.Log(4); math.Abs(got-want) > 1e-12 {
		t.Errorf("lnQ(2,3) = %g, want %g", got, want)
	}
}

// --- known answers: the example files ---

func load(t *testing.T, name, keep string) *Result {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if keep != "" {
		var out []string
		for _, l := range strings.Split(string(data), "\n") {
			if strings.Contains(l, keep) {
				out = append(out, l)
			}
		}
		data = []byte(strings.Join(out, "\n"))
	}
	ev, err := readEvents([]io.Reader{bytes.NewReader(data)}, "auto", true, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return analyze(ev, Options{Alpha: 1e-3, MaxClocks: 3})
}

func one(t *testing.T, r *Result) *Clock {
	t.Helper()
	if r.Verdict != "clock" || len(r.Clocks) != 1 {
		t.Fatalf("want exactly one clock, got verdict %q with %d clocks", r.Verdict, len(r.Clocks))
	}
	return r.Clocks[0]
}

func TestCronHiddenInErrors(t *testing.T) {
	c := one(t, load(t, "examples/app.log", "ERROR"))
	if math.Abs(c.Period-300) > 3*c.PeriodErr {
		t.Errorf("period %.6f ± %.6f, put in: 300", c.Period, c.PeriodErr)
	}
	if c.Cron != "2-59/5 * * * *" {
		t.Errorf("cron %q, put in: 2-59/5 * * * *", c.Cron)
	}
	if c.NEvents < 270 || c.NEvents > 305 {
		t.Errorf("%.0f events on the clock, put in: 288", c.NEvents)
	}
	if c.Wander != 0 {
		t.Errorf("a cron job must not be flagged as wandering")
	}
}

func TestSleepLoopIsNotCron(t *testing.T) {
	c := one(t, load(t, "examples/app.log", "cache refresh"))
	// The mean pass time actually written to the file is 90.4027 s.
	if math.Abs(c.Period-90.4027) > 0.005 {
		t.Errorf("period %.4f, in the file: 90.4027", c.Period)
	}
	if c.Round != 0 || c.Cron != "" {
		t.Errorf("a 90.4 s loop reported as round %v / cron %q", c.Round, c.Cron)
	}
	if c.Wander == 0 {
		t.Errorf("a sleep loop should be flagged as wandering")
	}
}

func TestBothClocksInWholeLog(t *testing.T) {
	r := load(t, "examples/app.log", "")
	if len(r.Clocks) != 2 {
		t.Fatalf("want the loop and the cron job, got %d clocks", len(r.Clocks))
	}
	var loop, cron bool
	for _, c := range r.Clocks {
		loop = loop || math.Abs(c.Period-90.4027) < 0.01
		cron = cron || (math.Abs(c.Period-300) < 0.05 && c.Cron == "2-59/5 * * * *")
	}
	if !loop || !cron {
		t.Errorf("loop found: %v, cron found: %v", loop, cron)
	}
}

func TestPollerInAccessLog(t *testing.T) {
	c := one(t, load(t, "examples/access.log", ""))
	if math.Abs(c.Period-37) > 3*c.PeriodErr+1e-3 {
		t.Errorf("period %.5f ± %.5f, put in: 37", c.Period, c.PeriodErr)
	}
	if c.Kind != "timer" || c.Cron != "" {
		t.Errorf("kind %q cron %q: a 37 s poller is a timer and not cron", c.Kind, c.Cron)
	}
}

func TestTwoMinutesOfTheHour(t *testing.T) {
	c := one(t, load(t, "examples/two_schedules.log", ""))
	if c.Round != 3600 || c.Cron != "0,10 * * * *" {
		t.Errorf("round %v cron %q, put in: 0,10 * * * *", c.Round, c.Cron)
	}
}

func TestNoClockInNoise(t *testing.T) {
	if r := load(t, "examples/noise.log", ""); r.Verdict != "no_clock" {
		t.Errorf("noise.log: verdict %q", r.Verdict)
	}
	r := load(t, "examples/incident.log", "")
	if r.Verdict != "no_clock" {
		t.Errorf("incident.log: verdict %q", r.Verdict)
	}
	if len(r.Warnings) == 0 || !strings.Contains(r.Warnings[0], "not steady") {
		t.Errorf("incident.log: the jump in rate must be warned about, got %v", r.Warnings)
	}
}

func TestRefusesTooFew(t *testing.T) {
	if r := load(t, "examples/too_few.log", ""); r.Verdict != "unusable" {
		t.Errorf("12 lines: verdict %q, want unusable", r.Verdict)
	}
}

// A documented failure: this loop is too irregular to fold, and scruff
// must say "no clock" rather than invent one.
func TestWobblyLoopIsMissed(t *testing.T) {
	if r := load(t, "examples/wobbly_loop.txt", ""); r.Verdict != "no_clock" {
		t.Errorf("wobbly_loop.txt: verdict %q", r.Verdict)
	}
}

// --- known answers: real recordings ---

// RXTE observation of pulsar B1509-58, 15 January 2011. The timing model
// shipped with the same data (PINT, J1513-5908_PKS_alldata_white.par) gives
// 6.595709 Hz on that day, i.e. 151.6137 ms, at the solar-system
// barycentre. The satellite moves with the Earth, so the period seen in
// raw arrival times is Doppler-shifted by up to 0.01%.
func TestRealPulsar(t *testing.T) {
	c := one(t, load(t, "examples/pulsar_b1509_rxte.txt", ""))
	const catalogue = 0.1516137
	if rel := math.Abs(c.Period-catalogue) / catalogue; rel > 1.5e-4 {
		t.Errorf("period %.7f s, catalogue %.7f s (off by %.3g)", c.Period, catalogue, rel)
	}
}

// A real `sleep 0.25` shell loop recorded on a Linux box, mixed with random
// events from a second process. The loop's own timestamps give a mean pass
// time of 252.953 ms.
func TestRealShellLoop(t *testing.T) {
	c := one(t, load(t, "examples/real_loop.txt", ""))
	if rel := math.Abs(c.Period-0.252953) / 0.252953; rel > 1e-3 {
		t.Errorf("period %.6f s, recorded mean pass time 0.252953 s", c.Period)
	}
	if c.Round != 0 {
		t.Errorf("a loop reported as a round period")
	}
}

// 27 years of commit times of a public repository: people work by the week.
func TestRealCommitHistory(t *testing.T) {
	r := load(t, "examples/curl_commits.txt", "")
	if r.Verdict != "clock" {
		t.Fatalf("verdict %q", r.Verdict)
	}
	c := r.Clocks[0]
	if c.Round != 604800 || c.Kind != "rhythm" {
		t.Errorf("first clock: round %v kind %q, want a 7-day rhythm", c.Round, c.Kind)
	}
}
