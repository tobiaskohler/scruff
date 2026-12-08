package main

import (
	"fmt"
	"math"
	"sort"
)

var weekdays = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// anchor turns a round period plus the wall-clock position of its pulses
// into the schedule a person would have typed.
func (a *analysis) anchor(c *Clock) {
	ev := a.ev
	P := c.Period
	if !c.RoundKnown {
		c.Hint = "the period is not measured sharply enough to say whether it is a round number"
		c.Short = "timer (round? unclear)"
		return
	}
	if c.Round == 0 {
		// Not round: a loop that sleeps a round time and then works a bit.
		nice := niceBelow(P)
		if nice > 0 && P-nice < 0.05*nice && P-nice > 3*c.PeriodErr {
			c.Hint = fmt.Sprintf("not a round number: consistent with a loop that waits %s and then spends about %s per pass (it drifts against the wall clock, so it is not cron)",
				fmtDur(nice), fmtDur(P-nice))
			c.Short = fmt.Sprintf("loop: %s + %s", fmtDur(nice), fmtDur(P-nice))
		} else {
			c.Hint = "not a round number: a free-running timer or loop, not a wall-clock schedule"
			c.Short = "free-running timer or loop"
		}
		return
	}
	if !ev.Absolute {
		c.Hint = fmt.Sprintf("a round %s; the input has no wall-clock times, so no schedule can be read off", fmtDur(c.Round))
		c.Short = "round, no wall-clock times"
		return
	}
	R := c.Round
	for i := range c.Pulses {
		c.Pulses[i].Offset = c.Pulses[i].Phase * P
	}
	if R < 60 || !isRoundish(R/60) {
		c.Hint = fmt.Sprintf("exactly %s within the error: an interval timer or poller (cron cannot go below, or between, whole minutes)", fmtDur(R))
		c.Short = "interval timer or poller"
		return
	}
	// Minute-grained round period: try to phrase it as cron.
	mainOff := c.Pulses[0].Offset
	sec := math.Mod(mainOff, 60)
	late := sec
	if late > 30 {
		late -= 60
	}
	Ri := int(math.Round(R))
	offMin := int(mainOff / 60)
	if late < 0 {
		offMin = (offMin + 1) % (Ri / 60)
	}
	hh, mm := offMin/60, offMin%60
	single := len(c.Pulses) == 1
	switch {
	case Ri == 60:
		c.Cron = "* * * * *"
		c.Anchor = "fires every minute"
	case 3600%Ri == 0:
		step := Ri / 60
		if single {
			if mm == 0 {
				c.Cron = fmt.Sprintf("*/%d * * * *", step)
			} else {
				c.Cron = fmt.Sprintf("%d-59/%d * * * *", mm, step)
			}
		}
		c.Anchor = fmt.Sprintf("fires at minute %d of every %d-minute block of the hour", mm, step)
		if Ri == 3600 {
			if single {
				c.Cron = fmt.Sprintf("%d * * * *", mm)
			} else {
				c.Cron = minuteList(c.Pulses) + " * * * *"
			}
			c.Anchor = fmt.Sprintf("fires at minute %d of every hour", mm)
			if !single {
				c.Anchor = fmt.Sprintf("fires at minutes %s of every hour", minuteList(c.Pulses))
			}
		}
	case 86400%Ri == 0 && Ri%3600 == 0:
		step := Ri / 3600
		if Ri == 86400 {
			c.Cron = fmt.Sprintf("%d %d * * *", mm, hh)
			c.Anchor = fmt.Sprintf("fires daily at %02d:%02d", hh, mm)
		} else {
			if hh == 0 {
				c.Cron = fmt.Sprintf("%d */%d * * *", mm, step)
			} else {
				c.Cron = fmt.Sprintf("%d %d-23/%d * * *", mm, hh, step)
			}
			c.Anchor = fmt.Sprintf("fires every %d hours at %02d:%02d, %02d:%02d, …", step, hh, mm, (hh+step)%24, mm)
		}
		if !single {
			c.Cron = ""
		}
	case Ri == 604800:
		day := offMin / 1440
		hh = (offMin % 1440) / 60
		c.Anchor = fmt.Sprintf("fires weekly, %s %02d:%02d", weekdays[day%7], hh, mm)
		if single {
			c.Cron = fmt.Sprintf("%d %d * * %d", mm, hh, (day+1)%7)
		}
	default:
		c.Hint = fmt.Sprintf("exactly %s within the error, but cron cannot express that step evenly: an interval scheduler (systemd timer, Kubernetes, in-process)", fmtDur(R))
		c.Short = "interval scheduler"
		return
	}
	if math.Abs(late) > 20 {
		c.Hint = fmt.Sprintf("events land %s away from the top of the minute: more likely an interval timer started at an arbitrary moment than cron", fmtDur(math.Abs(late)))
		c.Short = "interval timer"
		c.Cron = ""
	} else if c.Cron != "" {
		c.Hint = fmt.Sprintf("events land %.1f s after the minute", late)
		c.Short = fmt.Sprintf("cron, %.1f s after the minute", late)
		if late < 0 {
			c.Hint = fmt.Sprintf("events land %.1f s before the minute", -late)
			c.Short = fmt.Sprintf("cron, %.1f s before the minute", -late)
		}
	}
	if ev.ZoneNote != "" && Ri > 3600 {
		c.Anchor += " (" + zoneName(ev) + ")"
	}
}

func minuteList(ps []Pulse) string {
	var ms []int
	for _, p := range ps {
		ms = append(ms, int(math.Round(p.Offset/60))%60)
	}
	sort.Ints(ms)
	s := ""
	for i, m := range ms {
		if i > 0 {
			if m == ms[i-1] {
				continue
			}
			s += ","
		}
		s += fmt.Sprint(m)
	}
	return s
}

func zoneName(ev *Events) string {
	_, off := ev.Abs(0).Zone()
	if off == 0 {
		return "UTC"
	}
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	return fmt.Sprintf("UTC%s%02d:%02d", sign, off/3600, off%3600/60)
}

// niceBelow returns the largest "typed by a human" interval not above p.
func niceBelow(p float64) float64 {
	best := 0.0
	for _, base := range []float64{1e-3, 1e-2, 1e-1, 1, 10, 60, 600, 3600, 36000} {
		for _, k := range []float64{1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5, 9} {
			if v := base * k; v <= p && v > best {
				best = v
			}
		}
	}
	return best
}

func (a *analysis) rhythmNotes(c *Clock, t []float64, phase func(float64) float64) {
	ev := a.ev
	if !ev.Absolute || c.Round == 0 {
		if c.RoundKnown && c.Round == 0 {
			c.Hint = "a smooth cycle, not a sharp tick, and not a round wall-clock period"
		} else {
			c.Hint = "a smooth cycle, not a sharp tick: a load or activity pattern rather than a timer"
		}
		return
	}
	Ri := int(math.Round(c.Round))
	switch {
	case Ri == 86400:
		var hrs [24]int
		for _, x := range t {
			hrs[int(phase(x)*24)%24]++
		}
		hi, lo := 0, 0
		for h := range hrs {
			if hrs[h] > hrs[hi] {
				hi = h
			}
			if hrs[h] < hrs[lo] {
				lo = h
			}
		}
		c.Anchor = fmt.Sprintf("a daily rhythm: busiest hour %02d:00, quietest %02d:00 (%s)", hi, lo, zoneName(ev))
		c.Short = fmt.Sprintf("daily rhythm, busiest %02d:00", hi)
	case Ri == 604800:
		var days [7]int
		for _, x := range t {
			days[int(phase(x)*7)%7]++
		}
		hi, lo := 0, 0
		for d := range days {
			if days[d] > days[hi] {
				hi = d
			}
			if days[d] < days[lo] {
				lo = d
			}
		}
		c.Anchor = fmt.Sprintf("a weekly rhythm: busiest day %s, quietest %s (%s)", weekdays[hi], weekdays[lo], zoneName(ev))
		c.Short = fmt.Sprintf("weekly rhythm, busiest %s", weekdays[hi])
	default:
		c.Anchor = fmt.Sprintf("a smooth cycle of exactly %s within the error", fmtDur(c.Round))
	}
	c.Hint = "a smooth cycle, not a sharp tick: a load or activity pattern rather than a timer"
}
