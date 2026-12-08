package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

var columns = []string{"period", "error", "kind", "log10_chance", "events", "share", "cron", "schedule"}

// secondsText writes a period in seconds with as many decimals as its
// error supports: 300.0001 for 300.0001 ± 0.0004, 90.403 for 90.4032 ± 0.0014.
func secondsText(p, err float64) string {
	dec := 0
	if err > 0 {
		dec = int(math.Ceil(-math.Log10(err)))
	}
	dec = max(0, min(dec, 9))
	return strconv.FormatFloat(p, 'f', dec, 64)
}

func (c *Clock) cols() []string {
	what := c.Short
	switch {
	case what != "":
	case c.Kind == "rhythm":
		what = "smooth cycle"
	case c.Wander > 0:
		what = "loop"
	default:
		what = "timer"
	}
	return []string{
		secondsText(c.Period, c.PeriodErr),
		strconv.FormatFloat(roundSig(c.PeriodErr, 2), 'g', -1, 64),
		c.Kind,
		strconv.FormatFloat(math.Round(c.LnChance/math.Ln10*10)/10, 'f', 1, 64),
		strconv.FormatInt(int64(math.Round(c.NEvents)), 10),
		strconv.FormatFloat(c.Fraction, 'f', 3, 64),
		c.Cron,
		what,
	}
}

// found are the clocks that passed the test; with -at the one tested
// period counts only when it did.
func (r *Result) found() []*Clock {
	if r.Verdict != "clock" {
		return nil
	}
	return r.Clocks
}

// printResult writes the result in the format the flags ask for, the notes
// to stderr, and returns the exit status: 0 when a clock was found.
func printResult(w io.Writer, o options, r *Result, note func(string)) int {
	tty := stdoutTerminal(w)
	color := houseColor(o.color, tty)
	card := o.card || (tty && !o.plain && !o.long && !o.csv && !o.json)

	if !o.json {
		for _, s := range r.Warnings {
			note(s)
		}
		if r.Ev.Skipped > 0 {
			note(fmt.Sprintf("%s of %s lines had no timestamp (or one in another format than the rest) and were skipped",
				commas(int64(r.Ev.Skipped)), commas(int64(r.Ev.Lines))))
		}
		if !card {
			for _, s := range r.verdictNotes() {
				note(s)
			}
		}
	}

	found := r.found()
	switch {
	case o.json:
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		for _, rec := range r.records() {
			enc.Encode(rec)
		}
	case card:
		printCard(w, r, color)
	case o.csv:
		cw := csv.NewWriter(w)
		cw.Write(columns)
		for _, c := range found {
			cw.Write(c.cols())
		}
		cw.Flush()
	case o.long && tty:
		if len(found) > 0 {
			var rows [][]string
			for _, c := range found {
				row := c.cols()
				rows = append(rows, row)
			}
			houseTable(w, columns, rows, color, func(_, col int, cell string) string {
				if col == 6 {
					return "\x1b[32m" + cell + "\x1b[0m"
				}
				return cell
			}, fmt.Sprintf("%d %s · source: %s · in a pipe the same columns come tab-separated",
				len(found), plural(len(found), "clock", "clocks"), r.Query))
		}
	case o.long:
		for _, c := range found {
			fmt.Fprintln(w, strings.Join(c.cols(), "\t"))
		}
	default:
		p := painter{color}
		for _, c := range found {
			fmt.Fprintln(w, p.c("36", secondsText(c.Period, c.PeriodErr)))
		}
	}
	if len(found) == 0 {
		return 1
	}
	return 0
}

// verdictNotes say on stderr what the plain outputs cannot: why there is
// no answer, or what a silent answer rules out.
func (r *Result) verdictNotes() []string {
	N := len(r.Ev.T)
	switch {
	case r.Verdict == "unusable":
		return []string{"no answer: " + r.Unusable}
	case r.Verdict == "clock":
		return nil
	case r.At > 0:
		s := fmt.Sprintf("no clock at %s", fmtDur(r.At))
		if len(r.Clocks) > 0 {
			s += fmt.Sprintf(" (what the input shows there, clock-free input throws up %s)", chanceWords(r.Clocks[0].LnChance))
		}
		out := []string{s + fmt.Sprintf("; a sharp tick at that period behind %s of the events or more would have shown", pct(r.SharpFrac))}
		if len(r.Clocks) > 0 {
			out = append(out, r.Clocks[0].Notes...)
		}
		return out
	}
	out := []string{fmt.Sprintf("no clock found; a sharp tick behind %s of the events (about %s) or a smooth cycle moving %s of them would have shown, anywhere from %s to %s",
		pct(r.SharpFrac), commas(int64(math.Round(r.SharpFrac*float64(N)))), pct(r.SmoothFrac), fmtDur(r.MinPeriod), fmtDur(r.MaxPeriod))}
	if r.Spacing != nil && r.Spacing.Even {
		out = append(out, fmt.Sprintf("but the events are evenly spaced (typical gap %s, spread %.0f%%) without holding a fixed phase: one loop that drifts from pass to pass",
			fmtDur(r.Spacing.MedianGap), 100*r.Spacing.CV))
	}
	return out
}

type jsonPulse struct {
	OffsetSeconds float64 `json:"offset_seconds"`
	JitterSeconds float64 `json:"jitter_seconds"`
	Events        float64 `json:"events"`
}

// jsonRecord is one -json line: one clock, or, when there is none, one
// record that says so and why. The period comes first, as the key of the
// record; what was searched and where the input came from follow.
type jsonRecord struct {
	PeriodSeconds      *float64    `json:"period_seconds"` // null when no clock
	PeriodErrorSeconds *float64    `json:"period_error_seconds"`
	Period             string      `json:"period,omitempty"`
	Status             string      `json:"status"` // clock, no_clock, unusable
	Reason             string      `json:"reason,omitempty"`
	Kind               string      `json:"kind,omitempty"` // timer or rhythm
	Log10Chance        *float64    `json:"log10_chance"`
	Cycles             float64     `json:"cycles,omitempty"`
	EventsOnClock      float64     `json:"events_on_clock,omitempty"`
	Fraction           float64     `json:"fraction_of_events,omitempty"`
	RoundPeriodSeconds *float64    `json:"round_period_seconds"` // null: not round, or not measured sharply enough
	Cron               *string     `json:"cron"`                 // null: no cron line fits
	Schedule           string      `json:"schedule,omitempty"`
	Hint               string      `json:"hint,omitempty"`
	Pulses             []jsonPulse `json:"pulses,omitempty"`
	WanderSeconds      float64     `json:"wander_seconds"`
	ActiveSlices       int         `json:"active_slices"`
	Slices             int         `json:"slices"`
	FirstSeen          *string     `json:"first_seen"`
	LastSeen           *string     `json:"last_seen"`
	NextExpected       []string    `json:"next_expected"`
	Profile            []int       `json:"profile,omitempty"`
	Notes              []string    `json:"notes"`

	Events               int      `json:"events"`
	SkippedLines         int      `json:"skipped_lines"`
	Format               string   `json:"format"`
	FirstEvent           *string  `json:"first_event"`
	LastEvent            *string  `json:"last_event"`
	SpanSeconds          float64  `json:"span_seconds"`
	ResolutionSeconds    float64  `json:"resolution_seconds"` // 0: finer than a microsecond
	Zone                 string   `json:"zone,omitempty"`
	MinPeriodSeconds     *float64 `json:"min_period_seconds"`
	MaxPeriodSeconds     *float64 `json:"max_period_seconds"`
	TestedPeriodSeconds  *float64 `json:"tested_period_seconds"` // -at, else null
	Alpha                float64  `json:"alpha"`
	DetectableSharp      *float64 `json:"detectable_sharp_fraction"`
	DetectableSmooth     *float64 `json:"detectable_smooth_fraction"`
	BestCandidateSeconds *float64 `json:"best_candidate_seconds,omitempty"`
	BestCandidateChance  *float64 `json:"best_candidate_chance,omitempty"`
	MedianGapSeconds     *float64 `json:"median_gap_seconds"`
	GapSpread            *float64 `json:"gap_spread"`
	EvenlySpaced         bool     `json:"evenly_spaced"`
	Warnings             []string `json:"warnings"`
	Source               string   `json:"source"`
	Query                string   `json:"query"`
}

func ptr[T any](v T) *T { return &v }

// records turns a result into -json lines (and MCP answers).
func (r *Result) records() []jsonRecord {
	ev := r.Ev
	stamp := func(x float64) *string {
		if !ev.Absolute || len(ev.T) == 0 {
			return nil
		}
		return ptr(ev.Abs(x).Format(time.RFC3339))
	}
	base := jsonRecord{Status: r.Verdict, Reason: r.Unusable, Events: len(ev.T), SkippedLines: ev.Skipped, Format: ev.Format,
		FirstEvent: stamp(0), LastEvent: stamp(ev.Span()), SpanSeconds: round6(ev.Span()), ResolutionSeconds: ev.Res,
		Alpha: r.Alpha, Warnings: append([]string{}, r.Warnings...), Notes: []string{}, NextExpected: []string{},
		Source: "input", Query: r.Query}
	if ev.Absolute && len(ev.T) > 0 {
		base.Zone = zoneName(ev)
	}
	if r.Verdict != "unusable" {
		base.MinPeriodSeconds, base.MaxPeriodSeconds = ptr(round6(r.MinPeriod)), ptr(round6(r.MaxPeriod))
		base.DetectableSharp, base.DetectableSmooth = ptr(round6(r.SharpFrac)), ptr(round6(r.SmoothFrac))
	}
	if r.At > 0 {
		base.TestedPeriodSeconds = ptr(r.At)
	}
	if r.Spacing != nil {
		base.MedianGapSeconds, base.GapSpread, base.EvenlySpaced = ptr(round6(r.Spacing.MedianGap)), ptr(round6(r.Spacing.CV)), r.Spacing.Even
	}
	if len(r.Clocks) == 0 {
		if r.BestMiss != nil {
			base.BestCandidateSeconds = ptr(round6(1 / r.BestMiss.Freq))
			base.BestCandidateChance = ptr(round6(math.Min(1, math.Exp(r.BestMiss.LnP))))
		}
		if r.Verdict == "no_clock" {
			base.Reason = "nothing periodic above the detection limit"
		}
		return []jsonRecord{base}
	}
	var out []jsonRecord
	for _, c := range r.Clocks {
		j := base
		j.Status = "clock"
		if r.Verdict != "clock" {
			// Only the test result: describing the fold of a period that is
			// not there would read like a finding.
			j.Status, j.Reason = "no_clock", "the tested period is not distinguishable from chance"
			j.PeriodSeconds, j.PeriodErrorSeconds = ptr(roundSig(c.Period, 10)), ptr(round6(c.PeriodErr))
			j.Log10Chance = ptr(math.Round(c.LnChance/math.Ln10*10) / 10)
			j.Notes = append([]string{}, c.Notes...)
			out = append(out, j)
			continue
		}
		j.PeriodSeconds, j.PeriodErrorSeconds = ptr(roundSig(c.Period, 10)), ptr(round6(c.PeriodErr))
		j.Period, j.Kind = fmtPeriod(c.Period, c.PeriodErr), c.Kind
		j.Log10Chance = ptr(math.Round(c.LnChance/math.Ln10*10) / 10)
		j.Cycles, j.EventsOnClock, j.Fraction = math.Round(c.Cycles*10)/10, math.Round(c.NEvents), round6(c.Fraction)
		if c.Round > 0 {
			j.RoundPeriodSeconds = ptr(c.Round)
		}
		if c.Cron != "" {
			j.Cron = ptr(c.Cron)
		}
		j.Schedule, j.Hint, j.WanderSeconds = c.Anchor, c.Hint, round6(c.Wander)
		j.ActiveSlices, j.Slices, j.Profile = c.ActiveSlices, c.Slices, c.Profile
		j.Notes = append([]string{}, c.Notes...)
		for _, pu := range c.Pulses {
			j.Pulses = append(j.Pulses, jsonPulse{round6(pu.Phase * c.Period), round6(pu.Jitter), math.Round(pu.Events)})
		}
		if c.ActiveSlices > 0 {
			j.FirstSeen, j.LastSeen = stamp(c.FirstSeen), stamp(c.LastSeen)
		}
		j.NextExpected = []string{}
		for _, x := range c.Next {
			j.NextExpected = append(j.NextExpected, ev.Abs(x).Format(time.RFC3339Nano))
		}
		out = append(out, j)
	}
	return out
}
