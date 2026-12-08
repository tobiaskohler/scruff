package main

import (
	"fmt"
	"io"
	"math"
	"math/rand"
	"runtime"
	"sort"
	"sync"
	"time"
)

// The simulators below make inputs whose true answer is known. `scruff
// -selftest` runs them and prints how often scruff got it right, so the
// claims in the README can be re-measured by anyone holding the binary.

func simPoisson(rng *rand.Rand, n int, T float64) []float64 {
	t := make([]float64, n)
	for i := range t {
		t[i] = rng.Float64() * T
	}
	return t
}

// simBursty: clusters. Parents arrive at random, each brings a geometric
// number of followers within a few seconds (retries, fan-out, stack traces).
func simBursty(rng *rand.Rand, n int, T float64) []float64 {
	var t []float64
	for len(t) < n {
		p := rng.Float64() * T
		t = append(t, p)
		for rng.Float64() < 0.75 && len(t) < n {
			c := p + rng.ExpFloat64()*20
			if c < T {
				t = append(t, c)
			}
		}
	}
	return t
}

// simStep: the rate triples for the middle third (an incident, a deploy).
func simStep(rng *rand.Rand, n int, T float64) []float64 {
	t := make([]float64, 0, n)
	for len(t) < n {
		x := rng.Float64() * T
		if x > T/3 && x < 2*T/3 || rng.Float64() < 1.0/3 {
			t = append(t, x)
		}
	}
	return t
}

// simWave: a slow swell with a period longer than anything searched.
func simWave(rng *rand.Rand, n int, T float64) []float64 {
	t := make([]float64, 0, n)
	ph := rng.Float64() * 2 * math.Pi
	for len(t) < n {
		x := rng.Float64() * T
		if rng.Float64() < 0.5+0.45*math.Sin(2*math.Pi*x/(0.7*T)+ph) {
			t = append(t, x)
		}
	}
	return t
}

// simTimer: a wall-clock timer, tick k lands at phase + k*period + noise.
func simTimer(rng *rand.Rand, period, jitter, T float64) []float64 {
	var t []float64
	for x := rng.Float64() * period; x < T; x += period {
		if v := x + rng.NormFloat64()*jitter; v >= 0 && v < T {
			t = append(t, v)
		}
	}
	return t
}

// simLoop: a sleep loop; each pass takes period*(1 + noise), so timing
// errors add up and the loop wanders off any fixed phase.
func simLoop(rng *rand.Rand, period, relNoise, T float64) []float64 {
	var t []float64
	for x := rng.Float64() * period; x < T; x += period * (1 + rng.NormFloat64()*relNoise) {
		t = append(t, x)
	}
	return t
}

func eventsFrom(t []float64, quantum float64) *Events {
	s := append([]float64(nil), t...)
	if quantum > 0 {
		for i := range s {
			s[i] = math.Floor(s[i]/quantum) * quantum
		}
	}
	sort.Float64s(s)
	t0 := s[0]
	for i := range s {
		s[i] -= t0
	}
	return &Events{T: s, Loc: time.UTC, Res: quantum, Format: "number"}
}

// each runs fn for r = 0..runs-1 on all cores. Every run seeds its own
// generator, so the scorecard is identical from machine to machine.
func each(runs int, fn func(r int)) {
	var wg sync.WaitGroup
	next := make(chan int)
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range next {
				fn(r)
			}
		}()
	}
	for r := 0; r < runs; r++ {
		next <- r
	}
	close(next)
	wg.Wait()
}

func selftest(w io.Writer) int {
	const T = 21600.0 // six hours
	opt := Options{MinPeriod: 1, Alpha: 1e-3, MaxClocks: 3}
	start := time.Now()
	fail := false

	fmt.Fprintln(w, "scruff selftest — simulated inputs with known answers, six-hour span, default alpha 0.001")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "1. Inputs with NO clock in them (every reported clock is a false alarm)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "   input                                   runs   false clocks")
	nulls := []struct {
		name string
		n    int
		q    float64
		gen  func(*rand.Rand, int, float64) []float64
	}{
		{"random arrivals, 30 events", 30, 0, simPoisson},
		{"random arrivals, 300 events", 300, 0, simPoisson},
		{"random arrivals, 5,000 events", 5000, 0, simPoisson},
		{"random arrivals, 5,000, 1 s timestamps", 5000, 1, simPoisson},
		{"bursts (retries, fan-out), 5,000", 5000, 0, simBursty},
		{"rate triples for two hours, 5,000", 5000, 0, simStep},
		{"slow swell, 5,000", 5000, 0, simWave},
	}
	totalFalse, totalRuns := 0, 0
	for i, nc := range nulls {
		const runs = 300
		hit := make([]bool, runs)
		each(runs, func(r int) {
			rng := rand.New(rand.NewSource(int64(1000000*(i+1) + r)))
			res := analyze(eventsFrom(nc.gen(rng, nc.n, T), nc.q), opt)
			hit[r] = res.Verdict == "clock"
		})
		falseN := 0
		for _, h := range hit {
			if h {
				falseN++
			}
		}
		totalFalse += falseN
		totalRuns += runs
		fmt.Fprintf(w, "   %-38s  %4d   %d\n", nc.name, runs, falseN)
	}
	fmt.Fprintf(w, "   %-38s  %4d   %d\n", "total", totalRuns, totalFalse)
	if float64(totalFalse) > 0.01*float64(totalRuns) {
		fail = true
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "2. A 5-minute timer (72 ticks, 1 s jitter) hidden in random background")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "   timer's share   total    scruff says it    found   period within   median period")
	fmt.Fprintln(w, "   of all events   events   can see down to           3 sigma         error")
	for i, share := range []float64{0.20, 0.05, 0.03, 0.02, 0.01, 0.005} {
		const runs = 100
		perr := make([]float64, runs)
		sig := make([]float64, runs)
		lim := make([]float64, runs)
		tot := make([]int, runs)
		each(runs, func(r int) {
			rng := rand.New(rand.NewSource(int64(2000000*(i+1) + r)))
			tick := simTimer(rng, 300, 1, T)
			bg := simPoisson(rng, int(float64(len(tick))/share)-len(tick), T)
			tot[r] = len(tick) + len(bg)
			res := analyze(eventsFrom(append(tick, bg...), 0), opt)
			lim[r] = res.SharpFrac
			perr[r] = -1
			for _, c := range res.Clocks {
				if math.Abs(c.Period-300) < 3 {
					perr[r], sig[r] = math.Abs(c.Period-300), c.PeriodErr
					break
				}
			}
		})
		found, within := 0, 0
		var errs []float64
		for r := range perr {
			if perr[r] >= 0 {
				found++
				errs = append(errs, perr[r])
				if perr[r] <= 3*sig[r] {
					within++
				}
			}
		}
		med, win := "—", "—"
		if len(errs) > 0 {
			sort.Float64s(errs)
			med = fmtDur(errs[len(errs)/2])
			win = fmt.Sprintf("%d%%", 100*within/len(errs))
		}
		fmt.Fprintf(w, "   %-14s  %6d   %-15s   %3d%%    %-13s   %s\n", pct(share), tot[0], pct(lim[0]), 100*found/runs, win, med)
		if share >= 0.05 && found < 95 {
			fail = true
		}
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "3. A sleep loop that drifts (60 s per pass, nothing else in the input)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "   timing noise    clock found     flagged \"evenly spaced\"   neither")
	fmt.Fprintln(w, "   per pass        by folding      instead")
	for i, noise := range []float64{0.001, 0.01, 0.03, 0.10, 0.20, 0.30} {
		const runs = 100
		out := make([]int, runs)
		each(runs, func(r int) {
			rng := rand.New(rand.NewSource(int64(3000000*(i+1) + r)))
			res := analyze(eventsFrom(simLoop(rng, 60, noise, T), 0), opt)
			for _, c := range res.Clocks {
				if math.Abs(c.Period-60) < 3 {
					out[r] = 1
				}
			}
			if out[r] == 0 && res.Spacing != nil && res.Spacing.Even {
				out[r] = 2
			}
		})
		found, even := 0, 0
		for _, o := range out {
			if o == 1 {
				found++
			} else if o == 2 {
				even++
			}
		}
		fmt.Fprintf(w, "   %-13s   %3d%%            %3d%%                      %3d%%\n", pct(noise), 100*found/runs, 100*even/runs, 100*(runs-found-even)/runs)
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "4. Two timers at once (5 min and 7 min) in 1,000 events: 72 and 51 ticks")
	fmt.Fprintln(w)
	{
		const runs = 100
		got := make([]int, runs)
		extra := make([]int, runs)
		each(runs, func(r int) {
			rng := rand.New(rand.NewSource(int64(4000000 + r)))
			a := simTimer(rng, 300, 1, T)
			b := simTimer(rng, 420, 1, T)
			all := append(append(a, b...), simPoisson(rng, 1000-len(a)-len(b), T)...)
			res := analyze(eventsFrom(all, 0), opt)
			for _, c := range res.Clocks {
				switch {
				case math.Abs(c.Period-300) < 3:
					got[r] |= 1
				case math.Abs(c.Period-420) < 3:
					got[r] |= 2
				default:
					extra[r]++
				}
			}
		})
		both, one, wrong := 0, 0, 0
		for r := range got {
			if got[r] == 3 {
				both++
			} else if got[r] != 0 {
				one++
			}
			wrong += extra[r]
		}
		fmt.Fprintf(w, "   both found: %d%%   only one: %d%%   clocks reported that were not put in: %d\n", 100*both/runs, 100*one/runs, wrong)
		if both < 60 || wrong > 15 {
			fail = true
		}
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "5. -at 5m: testing the one suspected period instead of searching")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "   input                                  runs   search finds it   -at 5m says clock")
	atOpt := opt
	atOpt.At = 300
	for i, share := range []float64{0.02, 0.01, 0.005, 0} {
		const runs = 100
		viaSearch := make([]bool, runs)
		viaAt := make([]bool, runs)
		each(runs, func(r int) {
			rng := rand.New(rand.NewSource(int64(5000000*(i+1) + r)))
			var all []float64
			if share > 0 {
				tick := simTimer(rng, 300, 1, T)
				all = append(tick, simPoisson(rng, int(float64(len(tick))/share)-len(tick), T)...)
			} else {
				all = simPoisson(rng, 5000, T)
			}
			ev := eventsFrom(all, 0)
			for _, c := range analyze(ev, opt).Clocks {
				viaSearch[r] = viaSearch[r] || math.Abs(c.Period-300) < 3
			}
			viaAt[r] = analyze(ev, atOpt).Verdict == "clock"
		})
		ns, na := 0, 0
		for r := range viaAt {
			if viaSearch[r] {
				ns++
			}
			if viaAt[r] {
				na++
			}
		}
		name := fmt.Sprintf("5-minute timer, %s of the events", pct(share))
		if share == 0 {
			name = "no timer, 5,000 random events"
		}
		fmt.Fprintf(w, "   %-38s  %4d   %3d%%              %3d%%\n", name, runs, 100*ns/runs, 100*na/runs)
		if share == 0 && na > 1 {
			fail = true
		}
	}

	fmt.Fprintln(w)
	fmt.Fprintf(w, "ran in %.0f s\n", time.Since(start).Seconds())
	if fail {
		fmt.Fprintln(w, "RESULT: outside the expected bounds")
		return 1
	}
	fmt.Fprintln(w, "RESULT: within the expected bounds")
	return 0
}
