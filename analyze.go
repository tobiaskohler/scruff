package main

import (
	"fmt"
	"math"
	"sort"
)

const (
	maxBins   = 1 << 21 // time bins before padding; bounds memory and run time
	minEvents = 20
)

type Options struct {
	MinPeriod float64 // 0 = automatic
	MaxPeriod float64 // 0 = automatic
	Alpha     float64 // tolerated chance of a false clock per run
	MaxClocks int
	At        float64 // test this one period instead of searching (0 = search)
}

type Spacing struct {
	MedianGap float64
	CV        float64 // robust relative spread of the gaps
	Even      bool
}

type Result struct {
	Ev       *Events
	Verdict  string // "clock", "no_clock" or "unusable"
	Unusable string
	Warnings []string
	Clocks   []*Clock

	MinPeriod  float64
	MaxPeriod  float64
	At         float64 // the one period tested with -at, or 0
	Alpha      float64
	SharpFrac  float64 // smallest share of events a sharp tick needs to be found
	SmoothFrac float64 // same for a smooth cycle
	BestMiss   *candidate
	Spacing    *Spacing
	Query      string // where the timestamps came from: file names, or stdin
}

func analyze(ev *Events, opt Options) *Result {
	r := &Result{Ev: ev, Alpha: opt.Alpha}
	N := len(ev.T)
	T := ev.Span()
	unusable := func(format string, args ...interface{}) *Result {
		r.Verdict = "unusable"
		r.Unusable = fmt.Sprintf(format, args...)
		return r
	}
	if N == 0 {
		return unusable("no timestamps found in the input")
	}
	if N < minEvents {
		return unusable("only %d %s: with fewer than %d events a rhythm cannot be told from chance", N, plural(N, "timestamp", "timestamps"), minEvents)
	}
	if T <= 0 {
		return unusable("all %d timestamps are identical", N)
	}
	if ev.Res > 0 && T/ev.Res < 50 {
		return unusable("the input spans %s but its timestamps only resolve %s: too coarse to fold", fmtDur(T), fmtDur(ev.Res))
	}

	// Period range. Shortest: two time bins (and two timestamp steps).
	// Longest: a quarter of the span, so at least four cycles are seen.
	pmin := 2 * T / maxBins
	if ev.Res > 0 && pmin < 2*ev.Res {
		pmin = 2 * ev.Res
	}
	if opt.MinPeriod > pmin {
		pmin = opt.MinPeriod
	}
	dt := pmin / 2
	if ev.Res > 0 {
		dt = ev.Res * math.Ceil(dt/ev.Res-1e-9)
		pmin = 2 * dt
	}
	pmax := T / 4
	userMax := opt.MaxPeriod > 0 && opt.MaxPeriod < T/2
	if userMax {
		pmax = opt.MaxPeriod
	}
	if opt.At > 0 {
		r.At = opt.At
		switch {
		case opt.At < pmin:
			return unusable("-at %s is shorter than the shortest period the timestamps resolve (%s)", fmtDur(opt.At), fmtDur(pmin))
		case opt.At > T/2:
			return unusable("-at %s: the input spans %s, fewer than two cycles", fmtDur(opt.At), fmtDur(T))
		}
		if pmax < opt.At {
			pmax = opt.At
		}
	}
	if pmax < 4*pmin {
		return unusable("nothing to search: the longest period that fits (%s) is not above the shortest one the timestamps resolve (%s)", fmtDur(pmax), fmtDur(pmin))
	}
	r.MinPeriod, r.MaxPeriod = pmin, pmax

	// Things the reader should know before trusting the answer.
	if N < 50 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("only %d events: only a very regular clock can show, and its period will be rough", N))
	}
	maxGap, gapAt := 0.0, 0
	for i := 1; i < N; i++ {
		if g := ev.T[i] - ev.T[i-1]; g > maxGap {
			maxGap, gapAt = g, i
		}
	}
	if maxGap > 0.5*T {
		r.Warnings = append(r.Warnings, fmt.Sprintf("one silent gap covers %.0f%% of the span (after event %d): this looks like two separate recordings; analyse them one at a time", 100*maxGap/T, gapAt))
	}
	if ev.Res >= 1 && T/ev.Res < 600 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("timestamps resolve only %s over a span of %s: periods under %s are invisible", fmtDur(ev.Res), fmtDur(T), fmtDur(2*ev.Res)))
	}
	if ev.NoYear {
		r.Warnings = append(r.Warnings, "syslog timestamps carry no year: the most recent past year was assumed")
	}
	if ev.Lines > 0 && ev.Skipped*2 > ev.Lines {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d of %d lines had no usable timestamp and were skipped", ev.Skipped, ev.Lines))
	}

	a := &analysis{ev: ev, pmin: pmin, pmax: pmax, alpha: opt.Alpha, stages: stagesFor(N)}
	a.spec = buildSpectrum(ev.T, T, dt, pmax)

	// A rate that changes a lot over the input (an incident, a deploy, a
	// ramp) puts power at the longest periods that no noise floor can
	// separate from a slow rhythm. Say so and stay away from that range.
	if !userMax && opt.At == 0 {
		const parts = 8
		var cnt [parts]float64
		for _, x := range ev.T {
			i := int(x / T * parts)
			if i >= parts {
				i = parts - 1
			}
			cnt[i]++
		}
		mean := float64(N) / parts
		chi, lo, hi := 0.0, cnt[0], cnt[0]
		for _, c := range cnt {
			chi += (c - mean) * (c - mean) / mean
			lo, hi = math.Min(lo, c), math.Max(hi, c)
		}
		sd := math.Sqrt(chi * mean / parts)
		if sd/mean > 0.25 && chi/a.spec.White > 40 && T/16 > 4*pmin {
			pmax = T / 16
			a.pmax = pmax
			a.spec.setLongest(pmax)
			r.MaxPeriod = pmax
			r.Warnings = append(r.Warnings, fmt.Sprintf("the event rate is not steady (the busiest eighth of the span holds %s events, the quietest %s): slow rhythms cannot be told from that drift, so periods above %s were not searched (-max overrides)", commas(int64(hi)), commas(int64(lo)), fmtDur(pmax)))
		}
	}

	// What a silent result rules out: the weakest clock the search would
	// still have caught (astronomers call this the upper limit).
	lnTrials := a.spec.lnTrials(len(a.stages))
	if opt.At > 0 { // one period, not the whole spectrum: far fewer looks
		lnTrials = math.Log(float64(len(a.stages)) * 3)
	}
	need := func(m int) float64 {
		lo, hi := 0.0, 5000.0
		for i := 0; i < 60; i++ {
			mid := (lo + hi) / 2
			if lnQ(m, mid)+lnTrials < math.Log(opt.Alpha) {
				hi = mid
			} else {
				lo = mid
			}
		}
		return hi
	}
	sc := append([]float64(nil), a.spec.Scale[a.spec.KMin:]...)
	sort.Float64s(sc)
	noise := sc[len(sc)/2]
	mTop := a.stages[len(a.stages)-1]
	r.SharpFrac = math.Min(1, math.Sqrt(need(mTop)*noise/(float64(mTop)*float64(N))))
	r.SmoothFrac = math.Min(1, 2*math.Sqrt(need(1)*noise/float64(N)))

	r.Spacing = spacing(ev.T)
	if opt.At > 0 {
		// Search first: if the period asked for is a clock the search
		// finds anyway, that is the answer; otherwise the clocks found
		// are taken out before the one period is tested.
		r.Verdict = "no_clock"
		found, _ := a.findClocks(3)
		for _, c := range found {
			if math.Abs(1/c.Period-1/opt.At) < 0.5/T {
				r.Clocks, r.Verdict = []*Clock{c}, "clock"
				return r
			}
		}
		c := a.checkPeriod(opt.At, found)
		if c == nil {
			return r
		}
		r.Clocks = []*Clock{c}
		if c.LnChance < math.Log(opt.Alpha) {
			r.Verdict = "clock"
		}
		for _, k := range found {
			if n := opt.At / k.Period; n > 1.5 && math.Abs(n-math.Round(n))*k.Period < 0.5*k.Period*k.Period/T*math.Round(n) {
				c.Notes = append(c.Notes, fmt.Sprintf("%s is a whole multiple of the %s clock in the input, which repeats at %s by itself; that clock's lines were left out of this test",
					fmtDur(opt.At), fmtDur(k.Period), fmtDur(opt.At)))
			}
		}
		return r
	}
	r.Clocks, r.BestMiss = a.findClocks(opt.MaxClocks)
	if len(r.Clocks) > 0 {
		r.Verdict = "clock"
	} else {
		r.Verdict = "no_clock"
	}
	return r
}

// spacing looks at the gaps between consecutive events. It only means
// something when the input is a single stream, but then it catches the case
// folding cannot: a loop that is regular from one pass to the next yet
// drifts, so it never stays in phase with any fixed period.
func spacing(t []float64) *Spacing {
	if len(t) < 3 {
		return nil
	}
	g := make([]float64, len(t)-1)
	for i := 1; i < len(t); i++ {
		g[i-1] = t[i] - t[i-1]
	}
	sort.Float64s(g)
	med := g[len(g)/2]
	dev := make([]float64, len(g))
	for i, v := range g {
		dev[i] = math.Abs(v - med)
	}
	sort.Float64s(dev)
	s := &Spacing{MedianGap: med}
	if med > 0 {
		s.CV = 1.4826 * dev[len(dev)/2] / med
		s.Even = s.CV < 0.25
	}
	return s
}
