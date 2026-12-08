package main

import (
	"math"
	"sort"
)

// Pulse is one sharp bump in the folded profile.
type Pulse struct {
	Phase  float64 // position in the cycle, 0..1 (display phase)
	Jitter float64 // spread of the events around it, seconds
	Events float64 // events above background
	Offset float64 // seconds into the round wall-clock period, or -1
}

// Clock is one periodicity found in the input.
type Clock struct {
	Period    float64
	PeriodErr float64
	LnChance  float64 // log of the chance to see this in clock-free input
	Harmonics int
	Kind      string // "timer" (sharp ticks) or "rhythm" (smooth cycle)
	Cycles    float64

	Fraction   float64 // share of all events riding on the clock
	NEvents    float64
	Pulses     []Pulse
	Round      float64 // the round period it matches, or 0
	RoundKnown bool    // whether the measurement is sharp enough to tell
	Anchor     string
	Short      string // a few words for the columns
	Cron       string
	Hint       string
	Dominant   int     // harmonic holding the most power
	Wander     float64 // slice-to-slice drift of the tick, seconds (0 = holds its place)

	Slices       int
	ActiveSlices int
	FirstSeen    float64 // relative seconds, start of first active slice
	LastSeen     float64
	Next         []float64 // predicted next ticks, relative seconds

	Phase0    float64 // relative time that maps to display phase 0
	Profile   []int
	Waterfall [][]int
	RowStart  []float64
	Notes     []string
}

type analysis struct {
	ev     *Events
	spec   *Spectrum
	stages []int
	pmin   float64
	pmax   float64
	alpha  float64
}

// harmPowers returns the raw Fourier power of the event train at f, 2f, ...
// mf, computed from the exact arrival times (no binning). The transform of
// the observation window itself is subtracted, otherwise a plain constant
// rate would masquerade as power at long periods.
func (a *analysis) harmPowers(f float64, m, stride int) []float64 {
	t := a.ev.T
	T := a.ev.Span()
	re := make([]float64, m)
	im := make([]float64, m)
	n := 0
	w := 2 * math.Pi * f
	for i := 0; i < len(t); i += stride {
		s1, c1 := math.Sincos(w * t[i])
		c, s := c1, s1
		for h := 0; h < m; h++ {
			re[h] += c
			im[h] += s
			c, s = c*c1-s*s1, s*c1+c*s1
		}
		n++
	}
	out := make([]float64, m)
	for h := 0; h < m; h++ {
		wh := w * float64(h+1)
		rate := float64(n) / T
		wr := rate * math.Sin(wh*T) / wh
		wi := rate * (1 - math.Cos(wh*T)) / wh
		dr, di := re[h]-wr, im[h]-wi
		out[h] = (dr*dr + di*di) / float64(n)
	}
	return out
}

// fundamental walks down from a candidate frequency to the lowest frequency
// whose comb of harmonics is (nearly) complete. A sharp tick has equal power
// at f, 2f, 3f, ... so the search may latch onto any multiple; the true
// period is the one where no tooth of the comb is missing. fc must already
// be refined, so that every tooth is looked up in the right bin.
func (a *analysis) fundamental(fc float64, mc int) float64 {
	s := a.spec
	fmin := float64(s.KMin) * s.Df
	fmax := float64(s.KMax) * s.Df
	nmax := int(fc / fmin)
	if nmax > 20000 {
		nmax = 20000
	}
	best := 1
	for n := 2; n <= nmax; n++ {
		g := fc / float64(n)
		L := n * mc
		if L < 12 {
			L = 12
		}
		if L > 32 {
			L = 32
		}
		for float64(L)*g > fmax && L > 1 {
			L--
		}
		var own, extra []float64
		sum, present := 0.0, 0
		for h := 1; h <= L; h++ {
			p := s.at(float64(h) * g)
			if p == 1 { // a line removed with an earlier clock: no evidence either way
				continue
			}
			if h%n == 0 {
				own = append(own, p)
				continue
			}
			extra = append(extra, p)
			sum += p
			if p > 2 {
				present++
			}
		}
		// The teeth between the candidate's own lines must be there as a
		// set (most of them visible, jointly far beyond chance) and must
		// not be mere leakage from the strong lines next to them.
		if len(extra) < 4 || float64(present) < 0.55*float64(len(extra)) {
			continue
		}
		if lnQ(len(extra), sum)+math.Log(float64(nmax)) > math.Log(1e-3) {
			continue
		}
		if len(own) > 0 {
			sort.Float64s(own)
			sort.Float64s(extra)
			if extra[len(extra)/2] < 0.02*own[len(own)/2] {
				continue
			}
		}
		best = n
	}
	return fc / float64(best)
}

// refine maximises the summed harmonic power on the exact arrival times and
// returns the frequency, its 1-sigma error and the whitened harmonic powers.
func (a *analysis) refine(f0 float64, m int, half float64, skip func(f float64, h int) bool) (f, sigma float64, pw []float64) {
	T := a.ev.Span()
	stride := 1
	if len(a.ev.T) > 200000 {
		stride = len(a.ev.T) / 200000
	}
	score := func(f float64, st int) (float64, []float64) {
		p := a.harmPowers(f, m, st)
		sum := 0.0
		for h := range p {
			if skip != nil && skip(f, h+1) {
				p[h] = 0
				continue
			}
			p[h] /= a.spec.scaleAt(f * float64(h+1))
			sum += p[h]
		}
		return sum, p
	}
	step := 1 / (10 * T * float64(m))
	if step > half/4 {
		step = half / 4
	}
	bestF, bestS := f0, -1.0
	for x := f0 - half; x <= f0+half; x += step {
		if x <= 0 {
			continue
		}
		if sc, _ := score(x, stride); sc > bestS {
			bestS, bestF = sc, x
		}
	}
	// Parabola through the best point and its neighbours, on all events.
	y0, _ := score(bestF-step, 1)
	y1, p1 := score(bestF, 1)
	y2, _ := score(bestF+step, 1)
	f, pw = bestF, p1
	if d := y0 - 2*y1 + y2; d < 0 {
		sh := 0.5 * (y0 - y2) / d
		if sh > -1 && sh < 1 {
			f = bestF + sh*step
			_, pw = score(f, 1)
		}
	}
	// Error of a frequency measured from Fourier power (Ransom et al. 2002),
	// combined over harmonics: higher harmonics pin the period more tightly.
	w := 0.0
	for h, p := range pw {
		if p > 2 {
			w += float64((h+1)*(h+1)) * p
		}
	}
	if w < 1 {
		w = 1
	}
	sigma = 3 / (math.Pi * math.Sqrt(6*w) * T)
	return f, sigma, pw
}

func (a *analysis) findClocks(maxClocks int) (clocks []*Clock, bestMiss *candidate) {
	lnAlpha := math.Log(a.alpha)
	fmax := float64(a.spec.KMax) * a.spec.Df
	for tries := 0; len(clocks) < maxClocks && tries < maxClocks+6; tries++ {
		cand, ok := a.spec.search(a.stages)
		if !ok {
			break
		}
		// A second or third clock must clear a much higher bar: a strong
		// clock that is modulated (busier by day, shifted by daylight
		// saving) leaves faint side-lines that would otherwise be
		// reported as clocks of their own.
		bar := lnAlpha
		if len(clocks) > 0 {
			bar = lnAlpha + math.Log(1e-3)
		}
		if cand.LnP >= bar {
			if len(clocks) == 0 {
				c := cand
				bestMiss = &c
			}
			break
		}
		// Pin the candidate down on the exact arrival times, find which
		// multiple of the true period it is, then measure that period.
		T := a.ev.Span()
		f1, sig1, _ := a.refine(cand.Freq, cand.Mh, a.spec.Df/float64(cand.Mh), nil)
		f0 := a.fundamental(f1, cand.Mh)
		m := a.stages[len(a.stages)-1]
		for float64(m)*f0 > fmax && m > 1 {
			m /= 2
		}
		f, sigma, pw := a.refine(f0, m, math.Max(4*sig1*f0/f1, 0.05/T), nil)
		// What is left at a whole multiple of an accepted clock's frequency
		// (or a whole fraction of it) is that clock's residue, not news.
		residue := false
		for _, prev := range clocks {
			r := f * prev.Period
			if r < 1 {
				r = 1 / r
			}
			if math.Abs(r-math.Round(r)) < 0.015*r {
				residue = true
			}
		}
		if residue {
			a.spec.zap(f)
			continue
		}
		c := &Clock{Period: 1 / f, PeriodErr: sigma / (f * f), Harmonics: cand.Mh, LnChance: cand.LnP}
		c.Cycles = a.ev.Span() * f
		c.Dominant = dominant(pw)
		a.describe(c)
		clocks = append(clocks, c)
		a.spec.zap(f)
	}
	return clocks, bestMiss
}

// dominant is the harmonic holding clearly the most power (1 when none
// stands out): a cycle with structure inside it, such as two ticks.
func dominant(pw []float64) int {
	d := 1
	for h, p := range pw {
		if p > 4*pw[0] && p > pw[d-1] && p > 12 {
			d = h + 1
		}
	}
	return d
}

// checkPeriod tests one period the user names (-at). There is no search
// over the spectrum, so the chance is priced only for the few frequencies
// inside the window +-0.5/span around the period and the harmonic stages
// tried. The period must therefore be right to within about P^2/(2 span):
// "90s" does not find a loop that really takes 90.4 s over a day.
//
// Clocks already found in the input are not evidence for this one: a
// 5-minute tick has power at every multiple of 1/300 Hz, and the 7th
// harmonic of a 7-minute period sits on its 5th. Harmonics that coincide
// with a known clock's lines are left out of the sum.
func (a *analysis) checkPeriod(P float64, known []*Clock) *Clock {
	T := a.ev.Span()
	f0 := 1 / P
	fmax := float64(a.spec.KMax) * a.spec.Df
	shared := func(f float64, h int) bool {
		g := f * float64(h)
		for _, k := range known {
			n := math.Round(g * k.Period)
			if n >= 1 && math.Abs(g-n/k.Period) < 1/T {
				return true
			}
		}
		return false
	}
	best := math.Inf(1)
	var bf, bsig float64
	var bpw []float64
	bm, tried := 1, 0
	for _, m := range a.stages {
		if float64(m)*f0 > fmax {
			break
		}
		f, sig, pw := a.refine(f0, m, 0.5/T, shared)
		used, sum := 0, 0.0
		for h, p := range pw {
			if !shared(f, h+1) {
				used++
				sum += p
			}
		}
		if used == 0 {
			continue
		}
		tried++
		if lp := lnQ(used, sum); lp < best {
			best, bf, bsig, bpw, bm = lp, f, sig, pw, m
		}
	}
	if tried == 0 {
		return nil
	}
	lnP := best + math.Log(float64(tried)*3)
	if lnP > 0 {
		lnP = 0
	}
	c := &Clock{Period: 1 / bf, PeriodErr: bsig / (bf * bf), Harmonics: bm, LnChance: lnP}
	c.Cycles = T * bf
	c.Dominant = dominant(bpw)
	a.describe(c)
	return c
}
