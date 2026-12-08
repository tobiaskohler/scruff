package main

import (
	"fmt"
	"math"
	"sort"
)

const dispBins = 32

func isRoundish(v float64) bool { return math.Abs(v-math.Round(v)) < 1e-9 }

// describe folds the events at the clock's period and reads everything a
// person wants to know off the folded profile.
func (a *analysis) describe(c *Clock) {
	ev := a.ev
	t := ev.T
	N := len(t)
	P := c.Period
	T := ev.Span()

	// Is the period a round wall-clock number? Only claim it when the
	// measurement is sharp enough to tell the difference.
	// "Round" means whole milliseconds below 2 s, whole seconds up to ten
	// minutes, whole minutes up to a day and whole hours beyond.
	unit := 1.0
	switch {
	case P < 2:
		unit = 1e-3
	case P >= 86400:
		unit = 3600
	case P >= 600:
		unit = 60
	}
	if ev.Res > unit { // day stamps: round means whole days
		unit = ev.Res
	}
	near := math.Round(P/unit) * unit
	if 3*c.PeriodErr < 0.2*unit && near > 0 {
		c.RoundKnown = true
		if math.Abs(P-near) <= 3*c.PeriodErr+1e-9*P {
			c.Round = near
		}
	}

	// Display phase 0: aligned to the wall clock for round periods on real
	// timestamps, otherwise chosen later so the main pulse sits at 1/4.
	aligned := false
	c.Phase0 = 0
	if ev.Absolute && c.Round >= 1 && isRoundish(c.Round) {
		mid := ev.Abs(T / 2)
		_, off := mid.Zone()
		L := mid.Unix() + int64(off)
		R := int64(c.Round)
		shift := int64(0)
		if R%604800 == 0 {
			shift = 4 * 86400 // 1970-01-05 was a Monday
		}
		rem := (L - shift) % R
		c.Phase0 = T/2 - float64(rem) - float64(mid.Nanosecond())*1e-9
		aligned = true
	}

	nb := 32
	for nb < 256 && N/(nb*2) >= 8 {
		nb *= 2
	}
	phase := func(x float64) float64 {
		ph := math.Mod((x-c.Phase0)/P, 1)
		if ph < 0 {
			ph++
		}
		return ph
	}
	// Coarse timestamps (whole seconds, say) all sit on a grid, and a fold
	// finer than that grid shows the grid instead of the pulse. A stamp of
	// "12:00:07" means some moment in [07, 08), so spread each event evenly
	// over its own grid cell before folding.
	if ev.Res > 0 && P/ev.Res < 4096 {
		spread := make([]float64, N)
		for i, x := range t {
			spread[i] = x + ev.Res*math.Mod(float64(i)*0.6180339887498949, 1)
		}
		t = spread
	}
	prof := make([]int, nb)
	for _, x := range t {
		b := int(phase(x) * float64(nb))
		if b >= nb {
			b = nb - 1
		}
		prof[b]++
	}

	// Pulse detection: bins well above the median level.
	sorted := append([]int(nil), prof...)
	sort.Ints(sorted)
	base := float64(sorted[nb/2])
	thr := base + math.Max(4*math.Sqrt(base+1), 3)
	on := make([]bool, nb)
	nOn := 0
	for b, v := range prof {
		if float64(v) > thr {
			on[b] = true
			nOn++
		}
	}
	type group struct{ start, length int }
	var groups []group
	if nOn > 0 && nOn < nb {
		start := 0
		for on[start] || on[(start+1)%nb] || on[(start+2)%nb] { // begin in a clear stretch
			start++
			if start >= nb {
				break
			}
		}
		if start < nb {
			gap := 3
			for i := 0; i < nb; i++ {
				b := (start + i) % nb
				if !on[b] {
					gap++
					continue
				}
				if gap <= 2 && len(groups) > 0 { // bridge holes of one or two bins
					groups[len(groups)-1].length += gap + 1
				} else {
					groups = append(groups, group{b, 1})
				}
				gap = 0
			}
		}
	}
	// Sharp tick or smooth cycle? Decide on a coarse profile, where even a
	// faint broad bump is seen whole: a tick fills at most an eighth of it.
	coarse := make([]float64, dispBins)
	for b, v := range prof {
		coarse[b*dispBins/nb] += float64(v)
	}
	cs := append([]float64(nil), coarse...)
	sort.Float64s(cs)
	cbase := cs[dispBins/2]
	cOn := 0
	for _, v := range coarse {
		if v > cbase+math.Max(4*math.Sqrt(cbase+1), 3) {
			cOn++
		}
	}
	c.Kind = "rhythm"
	if cOn >= 1 && cOn <= dispBins/8 && len(groups) >= 1 && len(groups) <= 12 {
		c.Kind = "timer"
	}

	if c.Kind == "timer" {
		total := 0.0
		for _, g := range groups {
			// One extra bin on each side: a pulse rarely respects bin edges.
			lo := float64((g.start-1+nb)%nb) / float64(nb)
			width := float64(g.length+2) / float64(nb)
			var sx, sy float64
			var k int
			var ds []float64
			for _, x := range t {
				d := phase(x) - lo
				if d < 0 {
					d++
				}
				if d < width {
					ang := 2 * math.Pi * d
					sx += math.Cos(ang)
					sy += math.Sin(ang)
					ds = append(ds, d)
					k++
				}
			}
			if k == 0 {
				continue
			}
			mean := math.Atan2(sy, sx) / (2 * math.Pi)
			if mean < 0 {
				mean++
			}
			v := 0.0
			for _, d := range ds {
				v += (d - mean) * (d - mean)
			}
			p := Pulse{Phase: math.Mod(lo+mean, 1), Offset: -1}
			p.Events = float64(k) - base*float64(g.length+2)
			// Background events in the window are spread evenly across it;
			// take their share out of the scatter before calling it jitter.
			if bgN := base * float64(g.length+2); p.Events > 1 {
				v = (v - bgN*width*width/12) / p.Events
			} else {
				v /= float64(k)
			}
			if v < 0 {
				v = 0
			}
			p.Jitter = math.Sqrt(v) * P
			total += p.Events
			c.Pulses = append(c.Pulses, p)
		}
		sort.Slice(c.Pulses, func(i, j int) bool { return c.Pulses[i].Events > c.Pulses[j].Events })
		c.NEvents = total
		c.Fraction = total / float64(N)
		if !aligned && len(c.Pulses) > 0 {
			// Re-centre so the main pulse sits a quarter into the cycle.
			shift := c.Pulses[0].Phase - 0.25
			c.Phase0 += shift * P
			for i := range c.Pulses {
				c.Pulses[i].Phase = math.Mod(c.Pulses[i].Phase-shift+1, 1)
			}
		}
	} else {
		q := float64(sorted[nb/10])
		c.NEvents = float64(N) - q*float64(nb)
		c.Fraction = c.NEvents / float64(N)
		if !aligned {
			mx := 0
			for b, v := range prof {
				if v > prof[mx] {
					mx = b
				}
			}
			c.Phase0 += ((float64(mx)+0.5)/float64(nb) - 0.25) * P
		}
	}

	// Final display profile and time-resolved fold ("waterfall").
	rows := int(c.Cycles / 3)
	if rows > 12 {
		rows = 12
	}
	if rows < 3 {
		rows = 3
	}
	// A week is drawn in 28 columns (four per day) and a day in 24 (one
	// per hour), so the columns mean something; everything else in 32.
	nd := dispBins
	if aligned && int(math.Round(c.Round)) == 604800 {
		nd = 28
	} else if aligned && int(math.Round(c.Round)) == 86400 {
		nd = 24
	}
	c.Profile = make([]int, nd)
	c.Waterfall = make([][]int, rows)
	c.RowStart = make([]float64, rows)
	for r := range c.Waterfall {
		c.Waterfall[r] = make([]int, nd)
		c.RowStart[r] = T * float64(r) / float64(rows)
	}
	for _, x := range t {
		b := int(phase(x) * float64(nd))
		if b >= nd {
			b = nd - 1
		}
		r := int(x / T * float64(rows))
		if r >= rows {
			r = rows - 1
		}
		c.Profile[b]++
		c.Waterfall[r][b]++
	}

	if c.Kind == "timer" && len(c.Pulses) > 0 {
		a.activity(c, t, phase)
		a.anchor(c)
	} else {
		a.rhythmNotes(c, t, phase)
	}
	if c.Cycles < 8 {
		c.Notes = append(c.Notes, fmt.Sprintf("only %.1f cycles fit in the input: treat this one as a hint, not a finding", c.Cycles))
	}
	if c.Dominant > 1 {
		c.Notes = append(c.Notes, fmt.Sprintf("most of the power sits at 1/%d of the period (%s): the cycle has structure inside it", c.Dominant, fmtDur(P/float64(c.Dominant))))
	}
}

// activity asks when the clock was ticking: the span is cut into slices and
// each slice is tested for an excess of events at the pulse phase.
func (a *analysis) activity(c *Clock, t []float64, phase func(float64) float64) {
	T := a.ev.Span()
	P := c.Period
	S := int(c.Cycles / 2)
	if S > 48 {
		S = 48
	}
	// Slices must be long enough that a running clock cannot be missed in
	// one of them; a faint tick gets fewer, longer slices (or none).
	for S >= 2 {
		bg := (float64(len(t)) - c.NEvents) / float64(S) * 0.1
		if c.NEvents/float64(S) >= 5*math.Sqrt(bg+1)+3 {
			break
		}
		S /= 2
	}
	if S < 2 {
		return
	}
	// On-pulse window: +-3 jitter (at least 1% of the cycle) around each pulse.
	type win struct{ c, w float64 }
	var wins []win
	frac := 0.0
	for _, p := range c.Pulses {
		w := 3 * p.Jitter / P
		if w < 0.01 {
			w = 0.01
		}
		if w > 0.1 {
			w = 0.1
		}
		wins = append(wins, win{p.Phase, w})
		frac += 2 * w
	}
	if frac > 0.6 {
		return
	}
	inWin := func(ph float64) bool {
		for _, w := range wins {
			d := math.Abs(ph - w.c)
			if d > 0.5 {
				d = 1 - d
			}
			if d <= w.w {
				return true
			}
		}
		return false
	}
	onC := make([]float64, S)
	all := make([]float64, S)
	sx := make([]float64, S)
	sy := make([]float64, S)
	cn := make([]float64, S)
	lastOn := -1.0
	main := c.Pulses[0].Phase
	for _, x := range t {
		s := int(x / T * float64(S))
		if s >= S {
			s = S - 1
		}
		all[s]++
		ph := phase(x)
		if inWin(ph) {
			onC[s]++
			lastOn = x
		}
		if d := math.Abs(ph - main); d <= wins[0].w || 1-d <= wins[0].w {
			si, co := math.Sincos(2 * math.Pi * (ph - main))
			sx[s] += co
			sy[s] += si
			cn[s]++
		}
	}
	// Does the tick hold its place from slice to slice, or wander? A
	// wall-clock timer holds; a loop accumulates its timing errors.
	var offs, within []float64
	for s := 0; s < S; s++ {
		if cn[s] >= 4 {
			offs = append(offs, math.Atan2(sy[s], sx[s])/(2*math.Pi)*P)
			if r := math.Hypot(sx[s], sy[s]) / cn[s]; r > 0 && r < 1 {
				within = append(within, math.Sqrt(-2*math.Log(r))/(2*math.Pi)*P/math.Sqrt(cn[s]))
			} else {
				within = append(within, 0)
			}
		}
	}
	if len(offs) >= 4 {
		mean, v := 0.0, 0.0
		for _, o := range offs {
			mean += o
		}
		mean /= float64(len(offs))
		for _, o := range offs {
			v += (o - mean) * (o - mean)
		}
		wander := math.Sqrt(v / float64(len(offs)-1))
		sort.Float64s(within)
		expect := within[len(within)/2] // how well one slice pins the tick down
		if wander > 4*expect && wander > 0.002*P && wander > a.ev.Res {
			c.Wander = wander
			c.Notes = append(c.Notes, fmt.Sprintf("the tick wanders by about ± %s over the input, as a loop does and a wall-clock timer does not; the ± on the period is how well a steady clock fits, the real pass time varies more", fmtDur(wander)))
		}
	}
	c.Slices = S
	first, last := -1, -1
	for s := 0; s < S; s++ {
		off := all[s] - onC[s]
		exp := off * frac / (1 - frac)
		if onC[s] >= 2 && onC[s]-exp > 3*math.Sqrt(exp+1) {
			c.ActiveSlices++
			if first < 0 {
				first = s
			}
			last = s
		}
	}
	if first >= 0 {
		c.FirstSeen = T * float64(first) / float64(S)
		c.LastSeen = T * float64(last+1) / float64(S)
	}
	// Predict the next ticks if the clock was still running at the end.
	if last == S-1 && lastOn >= 0 && a.ev.Absolute {
		// A loop's side bumps are its wander, not ticks of their own.
		pulses := c.Pulses
		if c.Wander > 0 {
			pulses = pulses[:1]
		}
		var due []float64
		for _, pu := range pulses {
			n := math.Floor((T-c.Phase0)/P - pu.Phase)
			for k := 0; k < 5; k++ {
				if x := c.Phase0 + (n+float64(k)+pu.Phase)*P; x > T+3*pu.Jitter+a.ev.Res {
					due = append(due, x)
				}
			}
		}
		sort.Float64s(due)
		if len(due) > 3 {
			due = due[:3]
		}
		c.Next = due
	}
}
