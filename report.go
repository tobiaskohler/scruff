package main

import (
	"fmt"
	"io"
	"math"
	"strings"
)

// The reading view: what a person sees at a terminal, or with -card. It is
// for reading only; a pipe gets the plain lines, the columns or -json.

// painter colours by the house rules (cyan the identifier, dim what is
// secondary, green ok, yellow needs a look, red no answer); off, every
// method returns its argument unchanged, so the layout never depends on it.
type painter struct{ on bool }

func (p painter) c(code, s string) string {
	if !p.on {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

var bars = []rune(" ▁▂▃▄▅▆▇█")
var shades = []rune(" ░▒▓█")

func printCard(w io.Writer, r *Result, color bool) {
	p := painter{color}
	ev := r.Ev
	N := len(ev.T)
	T := ev.Span()

	if r.Verdict == "unusable" {
		fmt.Fprintf(w, "%s %s\n", p.c("31", "no answer:"), r.Unusable)
		return
	}
	head := fmt.Sprintf("%s events over %s", commas(int64(N)), fmtDur(T))
	if ev.Absolute {
		head += fmt.Sprintf(", %s → %s (%s)", ev.Abs(0).Format("2006-01-02 15:04"), ev.Abs(T).Format("2006-01-02 15:04"), zoneName(ev))
	}
	fmt.Fprintf(w, "%s\n", p.c("1", head))
	res := "finer than 1 µs"
	if ev.Res > 0 {
		res = fmtDur(ev.Res)
	}
	searched := fmt.Sprintf("searched periods from %s to %s", fmtDur(r.MinPeriod), fmtDur(r.MaxPeriod))
	if r.At > 0 {
		searched = fmt.Sprintf("tested one period, %s", fmtDur(r.At))
	}
	fmt.Fprintf(w, "%s\n", p.c("2", fmt.Sprintf("timestamps resolve %s · %s", res, searched)))
	if len(r.Warnings) > 0 {
		fmt.Fprintf(w, "%s\n", p.c("33", fmt.Sprintf("%d %s on stderr", len(r.Warnings), plural(len(r.Warnings), "warning", "warnings"))))
	}
	fmt.Fprintln(w)
	if r.At > 0 && r.Verdict != "clock" {
		fmt.Fprintf(w, "%s\n", p.c("1", "no clock at "+fmtDur(r.At)))
		if len(r.Clocks) > 0 {
			fmt.Fprintf(w, "  what the input shows at that period is what clock-free input throws up %s: not evidence\n", chanceWords(r.Clocks[0].LnChance))
		}
		fmt.Fprintf(w, "  a sharp tick at %s behind %s of the events or more would have shown\n", fmtDur(r.At), pct(r.SharpFrac))
		if len(r.Clocks) > 0 {
			for _, n := range r.Clocks[0].Notes {
				body := wrap("  note:", n, "    ")
				fmt.Fprintf(w, "  %s%s\n", p.c("33", "note:"), strings.TrimPrefix(body, "  note:"))
			}
		}
		return
	}

	if len(r.Clocks) == 0 {
		fmt.Fprintf(w, "%s\n", p.c("1", "no clock found"))
		if r.BestMiss != nil {
			ch := math.Exp(r.BestMiss.LnP)
			if ch > 1 {
				ch = 1
			}
			fmt.Fprintf(w, "  the best candidate (%s) is what clock-free input throws up %.0f times in 100: not evidence\n",
				fmtDur(1/r.BestMiss.Freq), 100*ch)
		}
		fmt.Fprintf(w, "  this rules out a sharp tick behind %s of the events or more (about %s events),\n", pct(r.SharpFrac), commas(int64(math.Round(r.SharpFrac*float64(N)))))
		fmt.Fprintf(w, "  and a smooth cycle moving %s of them or more, anywhere in the searched range\n", pct(r.SmoothFrac))
		if r.Spacing != nil && r.Spacing.Even {
			fmt.Fprintf(w, "\n  %s the events are evenly spaced (typical gap %s, spread %.0f%%) without holding a fixed\n  phase: a single loop that drifts from pass to pass. Its period is about the typical gap.\n",
				p.c("33", "but:"), fmtDur(r.Spacing.MedianGap), 100*r.Spacing.CV)
		}
		return
	}

	for i, c := range r.Clocks {
		if i > 0 {
			fmt.Fprintln(w)
		}
		word := "CLOCK"
		if r.At > 0 {
			word = "CHECKED"
		}
		title := fmt.Sprintf("%s %d   every %s", word, i+1, fmtPeriod(c.Period, c.PeriodErr))
		tail := "± " + fmtDur(c.PeriodErr)
		if c.Round > 0 {
			title = fmt.Sprintf("%s %d   every %s", word, i+1, fmtDur(c.Round))
			tail = fmt.Sprintf("measured %s ± %s", fmtPeriod(c.Period, c.PeriodErr), fmtDur(c.PeriodErr))
		}
		fmt.Fprintf(w, "%s   %s\n", p.c("1;36", title), p.c("2", tail))
		fmt.Fprintf(w, "  chance of this in clock-free input: %s\n", fmtChance(c.LnChance))
		if c.Kind == "timer" {
			jit := c.Pulses[0].Jitter
			js := "± " + fmtDur(jit)
			if ev.Res > 0 && jit < ev.Res {
				js = "below the timestamp resolution"
			}
			line := fmt.Sprintf("  sharp tick: about %s events (%s of the input) ride on it; jitter %s; %s cycles",
				commas(int64(math.Round(c.NEvents))), pct(c.Fraction), js, commas(int64(math.Round(c.Cycles))))
			fmt.Fprintln(w, wrap("  ", strings.TrimSpace(line), "    "))
			if len(c.Pulses) > 1 && c.Wander == 0 {
				fmt.Fprintf(w, "  %d ticks per cycle, at", len(c.Pulses))
				for _, pu := range sortedByPhase(c.Pulses) {
					fmt.Fprintf(w, " +%s", fmtDur(pu.Phase*c.Period))
				}
				fmt.Fprintln(w)
			}
		} else {
			fmt.Fprintf(w, "  smooth cycle: about %s of the events sit above the quiet-phase level; %s cycles\n", pct(c.Fraction), commas(int64(math.Round(c.Cycles))))
		}
		if c.Anchor != "" {
			s := "  " + c.Anchor
			if c.Cron != "" {
				s += "   " + p.c("32", "cron: "+c.Cron)
			}
			fmt.Fprintln(w, s)
		}
		if c.Hint != "" {
			fmt.Fprintln(w, wrap("  ", c.Hint, "    "))
		}
		if c.Slices > 0 {
			if c.ActiveSlices == c.Slices {
				fmt.Fprintf(w, "  ticking through the whole input (%d of %d time slices)\n", c.ActiveSlices, c.Slices)
			} else if c.ActiveSlices > 0 {
				fmt.Fprintf(w, "  ticking in %d of %d time slices, first around %s, last around %s\n", c.ActiveSlices, c.Slices,
					relTime(ev, c.FirstSeen, T), relTime(ev, c.LastSeen, T))
			}
		}
		if len(c.Next) > 0 {
			fmt.Fprintf(w, "  next ticks due:")
			layout := "15:04:05"
			if c.Period < 30 {
				layout = "15:04:05.000"
			}
			lastDay := ev.Abs(T).Format("2006-01-02")
			for _, x := range c.Next {
				at := ev.Abs(x)
				if at.Format("2006-01-02") != lastDay {
					fmt.Fprintf(w, " %s", at.Format("01-02 "+layout))
					continue
				}
				fmt.Fprintf(w, " %s", at.Format(layout))
			}
			fmt.Fprintln(w)
		}
		for _, n := range c.Notes {
			body := wrap("  note:", n, "    ")
			fmt.Fprintf(w, "  %s%s\n", p.c("33", "note:"), strings.TrimPrefix(body, "  note:"))
		}
		fmt.Fprintln(w)
		renderFold(w, r, c, p)
	}
	if r.At == 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "%s\n", p.c("2", fmt.Sprintf("a further sharp tick behind %s of the events or more would also have shown", pct(r.SharpFrac))))
	}
}

// wrap breaks long sentences at word boundaries so that warnings and notes
// stay readable in an 100-column terminal; continuation lines are indented.
func wrap(first, text, indent string) string {
	const width = 98
	var sb strings.Builder
	line := first
	n := len([]rune(first))
	space := first != "" && !strings.HasSuffix(first, " ")
	for _, word := range strings.Fields(text) {
		wl := len([]rune(word))
		if space && n+1+wl > width {
			sb.WriteString(line + "\n")
			line, n, space = indent, len([]rune(indent)), false
		}
		if space {
			line += " "
			n++
		}
		line += word
		n += wl
		space = true
	}
	sb.WriteString(line)
	return sb.String()
}

func sortedByPhase(ps []Pulse) []Pulse {
	out := append([]Pulse(nil), ps...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Phase < out[j-1].Phase; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func relTime(ev *Events, x, span float64) string {
	if ev.Absolute {
		return fmtTime(ev.Abs(x), span)
	}
	if x == 0 {
		return "start"
	}
	return "+" + compactDur(x)
}

// renderFold draws the picture: the folded profile on top (two cycles side
// by side, as pulsar papers do, so a pulse at the edge is not cut in half)
// and below it the same fold slice by slice in time. A clock that keeps
// time draws a vertical stripe; one that starts, stops or drifts shows it.
func renderFold(w io.Writer, r *Result, c *Clock, p painter) {
	ev := r.Ev
	const label = 13
	pad := strings.Repeat(" ", label)
	fmt.Fprintf(w, "%s%s\n", pad, p.c("2", "all events folded at the period (two cycles side by side)"))
	mx := 0
	for _, v := range c.Profile {
		if v > mx {
			mx = v
		}
	}
	const rows = 4
	for row := rows - 1; row >= 0; row-- {
		var sb strings.Builder
		for rep := 0; rep < 2; rep++ {
			for _, v := range c.Profile {
				lv := 0
				if mx > 0 {
					lv = int(math.Round(float64(v) / float64(mx) * rows * 8))
				}
				lv -= row * 8
				if lv < 0 {
					lv = 0
				}
				if lv > 8 {
					lv = 8
				}
				if row == 0 && lv == 0 && v > 0 {
					lv = 1
				}
				sb.WriteRune(bars[lv])
			}
		}
		fmt.Fprintf(w, "%s%s\n", pad, p.c("36", sb.String()))
	}
	fmt.Fprintf(w, "%s%s\n", pad, p.c("2", axis(ev, c)))
	T := ev.Span()
	for i, row := range c.Waterfall {
		// Each row is shaded against its own maximum, so a busy month does
		// not wash out a quiet one: the picture is about phase, not volume.
		cmax := 0
		for _, v := range row {
			if v > cmax {
				cmax = v
			}
		}
		var sb strings.Builder
		for rep := 0; rep < 2; rep++ {
			for _, v := range row {
				lv := 0
				if cmax > 0 && v > 0 {
					lv = int(4*float64(v)/float64(cmax) + 0.5)
				}
				if lv > 4 {
					lv = 4
				}
				sb.WriteRune(shades[lv])
			}
		}
		lab := relTime(ev, c.RowStart[i], T)
		fmt.Fprintf(w, "%s%s\n", p.c("2", fmt.Sprintf("%*s  ", label-2, lab)), sb.String())
	}
	fmt.Fprintf(w, "%s%s\n", pad, p.c("2", "↑ the same fold, one row per slice of time: a steady clock draws a vertical stripe"))
}

// axis labels one cycle of the fold and repeats it for the second.
func axis(ev *Events, c *Clock) string {
	n := len(c.Profile)
	one := []rune(strings.Repeat(" ", n))
	put := func(pos int, s string) {
		for i, ch := range []rune(s) {
			if pos+i < n {
				one[pos+i] = ch
			}
		}
	}
	switch n {
	case 28:
		for d := 0; d < 7; d++ {
			put(d*4, weekdays[d])
		}
	case 24:
		for q := 0; q < 4; q++ {
			put(q*6, fmt.Sprintf("%02dh", q*6))
		}
	default:
		for q := 0; q < 4; q++ {
			s := "0"
			if q > 0 {
				s = "+" + compactDur(c.Period*float64(q)/4)
			}
			put(q*n/4, s)
		}
	}
	return string(one) + string(one)
}
