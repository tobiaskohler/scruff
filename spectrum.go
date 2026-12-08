package main

import (
	"math"
	"sort"
)

// fft is an in-place radix-2 transform; len(re) must be a power of two.
func fft(re, im []float64) {
	n := len(re)
	j := 0
	for i := 1; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	half := n / 2
	cosT := make([]float64, half)
	sinT := make([]float64, half)
	for i := 0; i < half; i++ {
		s, c := math.Sincos(-2 * math.Pi * float64(i) / float64(n))
		cosT[i], sinT[i] = c, s
	}
	for size := 2; size <= n; size <<= 1 {
		h := size / 2
		step := n / size
		for start := 0; start < n; start += size {
			for k := 0; k < h; k++ {
				wr, wi := cosT[k*step], sinT[k*step]
				a := start + k
				b := a + h
				tr := re[b]*wr - im[b]*wi
				ti := re[b]*wi + im[b]*wr
				re[b] = re[a] - tr
				im[b] = im[a] - ti
				re[a] += tr
				im[a] += ti
			}
		}
	}
}

// Spectrum is the whitened power spectrum of the event train. Under "no
// clock" every bin of P is roughly exponential with mean 1, whatever the
// burstiness of the input: that is what makes the significance numbers
// portable from X-ray photons to log lines.
type Spectrum struct {
	M      int       // transform length
	Dt     float64   // bin width in seconds
	Df     float64   // frequency step, 1/(M*Dt)
	OS     float64   // bins per independent frequency (oversampling)
	P      []float64 // whitened power, bins 0..M/2-1
	Scale  []float64 // noise level each raw power was divided by
	KMin   int       // lowest searched bin (longest period)
	KMax   int       // highest searched bin (shortest period)
	N      int
	T      float64
	Trials float64 // independent frequencies searched
	White  float64 // flat noise level (1 for independent arrivals, more for bursts)
}

func nextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

// buildSpectrum bins the events, transforms, and divides out the local
// noise level (a running median, the standard cure for "red noise" in
// pulsar searches: slow drifts and bursts raise the low-frequency floor
// and would otherwise look like long periods).
func buildSpectrum(t []float64, T, dt, pmax float64) *Spectrum {
	nb := int(math.Ceil(T/dt)) + 1
	M := nextPow2(2 * nb)
	re := make([]float64, M)
	im := make([]float64, M)
	for _, x := range t {
		i := int(x / dt)
		if i >= nb {
			i = nb - 1
		}
		re[i]++
	}
	mean := float64(len(t)) / float64(nb)
	for i := 0; i < nb; i++ {
		re[i] -= mean
	}
	fft(re, im)
	half := M / 2
	s := &Spectrum{M: M, Dt: dt, Df: 1 / (float64(M) * dt), N: len(t), T: T}
	s.OS = float64(M) * dt / T
	s.P = make([]float64, half)
	n := float64(len(t))
	for k := 1; k < half; k++ {
		s.P[k] = (re[k]*re[k] + im[k]*im[k]) / n
	}
	re, im = nil, nil
	s.KMin = int(math.Ceil(1 / (pmax * s.Df)))
	if s.KMin < 1 {
		s.KMin = 1
	}
	s.KMax = half - 1
	s.whiten()
	s.Trials = float64(s.KMax-s.KMin) / s.OS
	if s.Trials < 1 {
		s.Trials = 1
	}
	return s
}

func (s *Spectrum) whiten() {
	half := len(s.P)
	s.Scale = make([]float64, half)
	type blk struct{ c, med float64 }
	var blocks []blk
	buf := make([]float64, 0, 4096)
	median := func(a, b int) float64 {
		buf = append(buf[:0], s.P[a:b]...)
		sort.Float64s(buf)
		med := buf[len(buf)/2]
		if med <= 0 {
			med = math.Ln2
		}
		return med / math.Ln2
	}
	// Narrow blocks at long periods, where the floor changes fast (a step
	// or a slow swell in the rate falls off like 1/f^2), wide blocks where
	// it is flat. Widths are in independent frequencies.
	a := s.KMin
	for a < half {
		wF := float64(a) / s.OS / 3
		if wF < 8 {
			wF = 8
		}
		if wF > 200 {
			wF = 200
		}
		w := int(wF*s.OS + 0.5)
		b := a + w
		if half-b < w/2 || b > half {
			b = half
		}
		blocks = append(blocks, blk{float64(a+b) / 2, median(a, b)})
		a = b
	}
	if len(blocks) == 0 {
		for k := range s.Scale {
			s.Scale[k] = 1
		}
		return
	}
	// The flat (white) level, from the upper half of the spectrum. The floor
	// is never taken below it, nor below the Poisson value of 1: a block
	// median that happens to come out low must not inflate anything.
	floor := 1.0
	if half-half/2 > 64 {
		if w0 := median(half/2, half); w0 > floor {
			floor = w0
		}
	}
	s.White = floor
	slope := 0.0
	if len(blocks) > 1 {
		slope = (math.Log(blocks[1].med) - math.Log(blocks[0].med)) / (math.Log(blocks[1].c) - math.Log(blocks[0].c))
		if slope > 0 {
			slope = 0
		}
		if slope < -3 {
			slope = -3
		}
	}
	bi := 0
	for k := 1; k < half; k++ {
		x := float64(k)
		for bi+1 < len(blocks) && x > blocks[bi+1].c {
			bi++
		}
		var v float64
		switch {
		case x <= blocks[0].c:
			v = blocks[0].med * math.Pow(x/blocks[0].c, slope)
		case bi+1 >= len(blocks):
			v = blocks[len(blocks)-1].med
		default:
			l, r := blocks[bi], blocks[bi+1]
			u := (math.Log(x) - math.Log(l.c)) / (math.Log(r.c) - math.Log(l.c))
			v = math.Exp(math.Log(l.med)*(1-u) + math.Log(r.med)*u)
		}
		if v < floor {
			v = floor
		}
		s.Scale[k] = v
		s.P[k] /= v
	}
	s.Scale[0] = s.Scale[1]
}

// lnTrials is the log of the number of independent looks the search takes:
// independent frequencies, times harmonic stages, times a factor for the
// finer-than-independent frequency grid.
func (s *Spectrum) lnTrials(stages int) float64 {
	return math.Log(s.Trials * float64(stages) * 3)
}

// setLongest moves the long-period end of the search.
func (s *Spectrum) setLongest(pmax float64) {
	s.KMin = int(math.Ceil(1 / (pmax * s.Df)))
	if s.KMin < 1 {
		s.KMin = 1
	}
	s.Trials = float64(s.KMax-s.KMin) / s.OS
	if s.Trials < 1 {
		s.Trials = 1
	}
}

func (s *Spectrum) bin(f float64) int { return int(f/s.Df + 0.5) }

// max3 reads the power at a frequency known to about one bin.
func (s *Spectrum) max3(f float64) float64 {
	k := s.bin(f)
	if k < 1 || k >= len(s.P) {
		return 0
	}
	v := s.P[k]
	if k > 1 && s.P[k-1] > v {
		v = s.P[k-1]
	}
	if k+1 < len(s.P) && s.P[k+1] > v {
		v = s.P[k+1]
	}
	return v
}

// at reads the power at an accurately known frequency.
func (s *Spectrum) at(f float64) float64 {
	k := s.bin(f)
	if k < 1 || k >= len(s.P) {
		return 0
	}
	return s.P[k]
}

func (s *Spectrum) scaleAt(f float64) float64 {
	k := s.bin(f)
	if k < s.KMin {
		k = s.KMin
	}
	if k >= len(s.Scale) {
		k = len(s.Scale) - 1
	}
	return s.Scale[k]
}

// lnQ is the log of the chance that the sum of m independent noise powers
// exceeds x (upper tail of a Gamma(m,1) variable).
func lnQ(m int, x float64) float64 {
	if x <= 0 {
		return 0
	}
	lx := math.Log(x)
	maxv := math.Inf(-1)
	terms := make([]float64, m)
	for i := 0; i < m; i++ {
		lg, _ := math.Lgamma(float64(i + 1))
		terms[i] = float64(i)*lx - lg
		if terms[i] > maxv {
			maxv = terms[i]
		}
	}
	sum := 0.0
	for _, v := range terms {
		sum += math.Exp(v - maxv)
	}
	r := -x + maxv + math.Log(sum)
	if r > 0 {
		r = 0
	}
	return r
}

type candidate struct {
	J    int     // bin of the top harmonic
	Mh   int     // harmonics summed
	LnP  float64 // log chance, all trials included
	Freq float64 // fundamental
}

func stagesFor(n int) []int {
	// Summing m harmonics uses 2m degrees of freedom; with few events the
	// harmonics stop being independent, so cap m by the event count.
	out := []int{1}
	for _, m := range []int{2, 4, 8, 16, 32} {
		if n >= 12*m {
			out = append(out, m)
		}
	}
	return out
}

// search runs the incoherent harmonic-sum search: for every trial frequency
// add up the power at f, 2f, ..., mf. A sharp tick puts equal power in many
// harmonics, a smooth rhythm in one; trying m = 1,2,4,...,32 covers both.
func (s *Spectrum) search(stages []int) (best candidate, found bool) {
	lnTrials := s.lnTrials(len(stages))
	best.LnP = math.Inf(1)
	for _, m := range stages {
		lo := s.KMin * m
		if lo > s.KMax {
			continue
		}
		// First find the largest sum for this m, then price only that one.
		bestS, bestJ := -1.0, -1
		for j := lo; j <= s.KMax; j++ {
			sum := 0.0
			for h := 1; h <= m; h++ {
				sum += s.P[(j*h+m/2)/m]
			}
			if sum > bestS {
				bestS, bestJ = sum, j
			}
		}
		if bestJ < 0 {
			continue
		}
		lp := lnQ(m, bestS) + lnTrials
		if lp < best.LnP {
			best = candidate{J: bestJ, Mh: m, LnP: lp, Freq: float64(bestJ) * s.Df / float64(m)}
			found = true
		}
	}
	return best, found
}

// zap removes a known clock from the spectrum (every harmonic line that is
// visibly there) so the next search can find a second one underneath.
func (s *Spectrum) zap(f0 float64) {
	if f0 <= 0 {
		return
	}
	for h := 1; ; h++ {
		f := float64(h) * f0
		c := s.bin(f)
		if c > s.KMax {
			break
		}
		peak := 0.0
		w0 := int(math.Ceil(2 * s.OS))
		for k := c - w0; k <= c+w0; k++ {
			if k >= 1 && k < len(s.P) && s.P[k] > peak {
				peak = s.P[k]
			}
		}
		if peak < 4 && h > 4 {
			continue
		}
		// A strong line leaks into its neighbours as 1/distance^2, and a
		// clock that wanders smears its lines: widen until the power is
		// back at the floor (but never past the midpoint to the next line).
		w := int(math.Ceil(s.OS * math.Max(2, math.Sqrt(peak)/math.Pi)))
		limit := int(0.45 * f0 / s.Df)
		probe := int(math.Ceil(2 * s.OS))
		for w < limit {
			hot := false
			for d := w + 1; d <= w+probe; d++ {
				if (c-d >= 1 && s.P[c-d] > 4) || (c+d < len(s.P) && s.P[c+d] > 4) {
					hot = true
					break
				}
			}
			if !hot {
				break
			}
			w += probe
		}
		if w > limit && limit >= 1 {
			w = limit
		}
		for k := c - w; k <= c+w; k++ {
			if k >= 1 && k < len(s.P) {
				s.P[k] = 1
			}
		}
	}
}
