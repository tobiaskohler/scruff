package main

import (
	"fmt"
	"math"
	"time"
)

// Formatting shared by the reading view, the columns and -json.

func fmtDur(s float64) string {
	neg := ""
	if s < 0 {
		neg, s = "-", -s
	}
	switch {
	case s < 1e-3:
		return fmt.Sprintf("%s%.3g µs", neg, s*1e6)
	case s < 1:
		return fmt.Sprintf("%s%.3g ms", neg, s*1e3)
	case s < 60:
		return fmt.Sprintf("%s%.3g s", neg, s)
	case s < 3600:
		whole := int(math.Round(s))
		m, r := whole/60, whole%60
		if r == 0 {
			return fmt.Sprintf("%s%d min", neg, m)
		}
		return fmt.Sprintf("%s%d min %d s", neg, m, r)
	case s < 86400:
		h := int(s / 3600)
		m := int(math.Round((s - float64(h)*3600) / 60))
		if m == 60 {
			h, m = h+1, 0
		}
		if m == 0 {
			return fmt.Sprintf("%s%d h", neg, h)
		}
		return fmt.Sprintf("%s%d h %d min", neg, h, m)
	case s >= 730*86400:
		return fmt.Sprintf("%s%.1f years", neg, s/(365.25*86400))
	default:
		d := int(s / 86400)
		h := int(math.Round((s - float64(d)*86400) / 3600))
		if h == 24 {
			d, h = d+1, 0
		}
		if h == 0 {
			return fmt.Sprintf("%s%d d", neg, d)
		}
		return fmt.Sprintf("%s%d d %d h", neg, d, h)
	}
}

// fmtPeriod prints a period with as many digits as its error supports.
func fmtPeriod(p, err float64) string {
	if p < 60 {
		unit, name := 1.0, "s"
		if p < 1 {
			unit, name = 1e-3, "ms"
		}
		if p < 1e-3 {
			unit, name = 1e-6, "µs"
		}
		dec := int(math.Ceil(-math.Log10(err / unit)))
		if dec < 0 {
			dec = 0
		}
		if dec > 7 {
			dec = 7
		}
		return fmt.Sprintf("%.*f %s", dec, p/unit, name)
	}
	dec := int(math.Ceil(-math.Log10(err)))
	if dec < 0 {
		dec = 0
	}
	if dec > 6 {
		dec = 6
	}
	scale := math.Pow(10, float64(dec))
	p = math.Round(p*scale) / scale
	d := int(p / 86400)
	r := p - float64(d)*86400
	h := int(r / 3600)
	r -= float64(h) * 3600
	m := int(r / 60)
	sec := r - float64(m)*60
	out := ""
	if d > 0 {
		out += fmt.Sprintf("%d d ", d)
	}
	if d > 0 || h > 0 {
		out += fmt.Sprintf("%d h ", h)
	}
	if err >= 1800 {
		return out[:len(out)-1]
	}
	out += fmt.Sprintf("%d min", m)
	if err >= 30 {
		return out
	}
	return out + fmt.Sprintf(" %.*f s", dec, sec)
}

func fmtChance(ln float64) string {
	l10 := -ln / math.Ln10
	switch {
	case l10 < 3:
		return fmt.Sprintf("1 in %.0f", math.Pow(10, l10))
	case l10 < 6:
		return fmt.Sprintf("1 in %s", commas(int64(math.Pow(10, l10))))
	default:
		return fmt.Sprintf("1 in 10^%.0f", math.Floor(l10))
	}
}

func commas(n int64) string {
	s := fmt.Sprint(n)
	out := ""
	for i, ch := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out += ","
		}
		out += string(ch)
	}
	return out
}

func fmtTime(t time.Time, span float64) string {
	switch {
	case span < 86400:
		return t.Format("15:04:05")
	case span < 400*86400:
		return t.Format("01-02 15:04")
	default:
		return t.Format("2006-01-02")
	}
}

func pct(f float64) string {
	v := 100 * f
	switch {
	case v >= 10:
		return fmt.Sprintf("%.0f%%", v)
	case v >= 1:
		return fmt.Sprintf("%.1f%%", v)
	default:
		return fmt.Sprintf("%.2f%%", v)
	}
}

func compactDur(s float64) string {
	switch {
	case s < 1e-3:
		return fmt.Sprintf("%.0fµs", s*1e6)
	case s < 1:
		return fmt.Sprintf("%.3gms", s*1e3)
	case s < 60:
		return fmt.Sprintf("%.3gs", s)
	case s < 3600:
		return fmt.Sprintf("%.3gm", s/60)
	case s < 86400:
		return fmt.Sprintf("%.3gh", s/3600)
	default:
		return fmt.Sprintf("%.3gd", s/86400)
	}
}

func round6(x float64) float64 { return roundSig(x, 6) }

func roundSig(x float64, digits int) float64 {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	mag := math.Pow(10, float64(digits)-math.Ceil(math.Log10(math.Abs(x))))
	return math.Round(x*mag) / mag
}

// chanceWords says a chance that is not small: "52 times in 100".
func chanceWords(ln float64) string {
	ch := math.Min(1, math.Exp(ln))
	if ch < 0.01 {
		return fmt.Sprintf("only %s", fmtChance(ln))
	}
	return fmt.Sprintf("%.0f times in 100", 100*ch)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
