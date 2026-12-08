package main

import (
	"bufio"
	"encoding/json"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Events is the parsed input: one arrival time per event.
type Events struct {
	T        []float64 // seconds since the first event, sorted
	Sec0     int64     // whole seconds of the first event (Unix time if Absolute)
	Nsec0    int64
	Absolute bool           // timestamps are wall-clock times
	Loc      *time.Location // zone used to describe wall-clock offsets
	ZoneNote string         // how the zone was chosen
	Res      float64        // timestamp resolution in seconds (0 = finer than 1 µs)
	Lines    int
	Skipped  int
	Format   string
	NoYear   bool
}

func (e *Events) Span() float64 {
	if len(e.T) == 0 {
		return 0
	}
	return e.T[len(e.T)-1]
}

// Abs converts a relative time back to a wall-clock time.
func (e *Events) Abs(rel float64) time.Time {
	whole := int64(rel)
	if rel < 0 {
		whole--
	}
	frac := rel - float64(whole)
	return time.Unix(e.Sec0+whole, e.Nsec0+int64(frac*1e9)).In(e.Loc)
}

var (
	reISO    = regexp.MustCompile(`(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2}):(\d{2})(?:[.,](\d{1,9}))?(?: ?(Z|[+-]\d{2}:?\d{2})\b)?`)
	reCLF    = regexp.MustCompile(`(\d{2})/([A-Za-z]{3})/(\d{4}):(\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(?: ([+-]\d{4}))?`)
	reSyslog = regexp.MustCompile(`\b(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) {1,2}(\d{1,2}) (\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?`)
	reNum    = regexp.MustCompile(`^\s*(\d+)(?:\.(\d+))?(?:[\s,;|]|$)`)
)

var months = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}

const (
	fmtJSON = iota
	fmtISO
	fmtCLF
	fmtSyslog
	fmtDate
	fmtNum
	nFmt
)

var fmtNames = [nFmt]string{"json", "iso8601", "clf", "syslog", "date", "number"}

// jsonTimeKeys are the fields of a JSON Lines record that hold the time of
// the event, in the order they are tried. "date" is how every tool of the
// family names a day; "fetched_at" is deliberately not here: it is when a
// tool asked its source, not when the thing happened.
var jsonTimeKeys = []string{"ts", "time", "timestamp", "@timestamp", "datetime", "t", "epoch", "date"}

type rawEvent struct {
	sec  int64
	nsec int64
	f    int8
	abs  bool
	off  int32 // zone offset in seconds, or noOff
}

const noOff = int32(1 << 30)

func fracToNsec(s string) int64 {
	if s == "" {
		return 0
	}
	if len(s) > 9 {
		s = s[:9]
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	for i := len(s); i < 9; i++ {
		n *= 10
	}
	return n
}

func parseOffset(s string) int32 {
	if s == "" {
		return noOff
	}
	if s == "Z" {
		return 0
	}
	sign := int32(1)
	if s[0] == '-' {
		sign = -1
	}
	d := strings.ReplaceAll(s[1:], ":", "")
	if len(d) != 4 {
		return noOff
	}
	h, _ := strconv.Atoi(d[:2])
	m, _ := strconv.Atoi(d[2:])
	return sign * int32(h*3600+m*60)
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// civil builds Unix seconds for a wall-clock reading, in a fixed offset if
// the line carried one, otherwise in loc.
func civil(y int, mo time.Month, d, h, mi, s int, off int32, loc *time.Location) int64 {
	if off != noOff {
		return time.Date(y, mo, d, h, mi, s, 0, time.UTC).Unix() - int64(off)
	}
	return time.Date(y, mo, d, h, mi, s, 0, loc).Unix()
}

func numeric(whole, frac, unit string) (sec, nsec int64, abs bool, ok bool) {
	if len(whole) > 19 {
		return 0, 0, false, false
	}
	v, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, 0, false, false
	}
	u := unit
	if u == "auto" {
		switch {
		case v >= 1e17:
			u = "ns"
		case v >= 1e14:
			u = "us"
		case v >= 1e11:
			u = "ms"
		default:
			u = "s"
		}
	}
	fn := fracToNsec(frac)
	switch u {
	case "ns":
		sec, nsec = v/1e9, v%1e9
	case "us":
		sec, nsec = v/1e6, (v%1e6)*1e3+fn/1e6
	case "ms":
		sec, nsec = v/1e3, (v%1e3)*1e6+fn/1e3
	default:
		sec, nsec = v, fn
	}
	// 1990-01-01 .. 2100-01-01 counts as a wall-clock (Unix) time.
	abs = sec >= 631152000 && sec < 4102444800
	return sec, nsec, abs, true
}

type parser struct {
	unit string
	loc  *time.Location
	now  time.Time
	last int
}

func (p *parser) try(f int, line string) (rawEvent, bool) {
	switch f {
	case fmtISO:
		m := reISO.FindStringSubmatch(line)
		if m == nil {
			return rawEvent{}, false
		}
		off := parseOffset(m[8])
		sec := civil(atoi(m[1]), time.Month(atoi(m[2])), atoi(m[3]), atoi(m[4]), atoi(m[5]), atoi(m[6]), off, p.loc)
		return rawEvent{sec, fracToNsec(m[7]), fmtISO, true, off}, true
	case fmtCLF:
		m := reCLF.FindStringSubmatch(line)
		if m == nil {
			return rawEvent{}, false
		}
		mo, ok := months[strings.ToLower(m[2])]
		if !ok {
			return rawEvent{}, false
		}
		off := parseOffset(m[8])
		sec := civil(atoi(m[3]), mo, atoi(m[1]), atoi(m[4]), atoi(m[5]), atoi(m[6]), off, p.loc)
		return rawEvent{sec, fracToNsec(m[7]), fmtCLF, true, off}, true
	case fmtSyslog:
		m := reSyslog.FindStringSubmatch(line)
		if m == nil {
			return rawEvent{}, false
		}
		mo := months[strings.ToLower(m[1])]
		y := p.now.Year()
		sec := civil(y, mo, atoi(m[2]), atoi(m[3]), atoi(m[4]), atoi(m[5]), noOff, p.loc)
		if sec > p.now.Unix()+86400 { // no year in syslog stamps: assume the most recent past one
			sec = civil(y-1, mo, atoi(m[2]), atoi(m[3]), atoi(m[4]), atoi(m[5]), noOff, p.loc)
		}
		return rawEvent{sec, fracToNsec(m[6]), fmtSyslog, true, noOff}, true
	case fmtJSON:
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			return rawEvent{}, false
		}
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			return rawEvent{}, false
		}
		for _, k := range jsonTimeKeys {
			switch v := rec[k].(type) {
			case string:
				for _, f := range []int{fmtISO, fmtDate, fmtNum} {
					if ev, ok := p.try(f, strings.TrimSpace(v)); ok {
						ev.f = fmtJSON
						return ev, true
					}
				}
			case float64:
				whole, frac, _ := strings.Cut(strconv.FormatFloat(v, 'f', -1, 64), ".")
				if sec, nsec, abs, ok := numeric(whole, frac, p.unit); ok {
					return rawEvent{sec, nsec, fmtJSON, abs, noOff}, true
				}
			}
		}
		return rawEvent{}, false
	case fmtDate:
		// A day on its own, as the family prints it: the first tab column
		// or the first CSV field is yyyy-mm-dd and nothing more.
		v, _, _ := strings.Cut(line, "\t")
		v, _, _ = strings.Cut(v, ",")
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if idKind(v) != kindDate {
			return rawEvent{}, false
		}
		// A day has no zone; it is read as UTC midnight so that every day
		// is exactly 86,400 s long and a weekly fold never shifts by an
		// hour at a daylight-saving change.
		d, _ := time.Parse("2006-01-02", v)
		return rawEvent{d.Unix(), 0, fmtDate, true, 0}, true
	case fmtNum:
		m := reNum.FindStringSubmatch(line)
		if m == nil {
			return rawEvent{}, false
		}
		sec, nsec, abs, ok := numeric(m[1], m[2], p.unit)
		if !ok {
			return rawEvent{}, false
		}
		return rawEvent{sec, nsec, fmtNum, abs, noOff}, true
	}
	return rawEvent{}, false
}

func (p *parser) line(line string) (rawEvent, bool) {
	// A JSON Lines record is read by its fields only: a timestamp found
	// elsewhere in it (fetched_at, a date inside a message) is not the
	// time of the event.
	if t := strings.TrimSpace(line); strings.HasPrefix(t, "{") && json.Valid([]byte(t)) {
		return p.try(fmtJSON, t)
	}
	if ev, ok := p.try(p.last, line); ok {
		return ev, true
	}
	for f := 0; f < nFmt; f++ {
		if f == p.last {
			continue
		}
		if ev, ok := p.try(f, line); ok {
			p.last = f
			return ev, true
		}
	}
	return rawEvent{}, false
}

// readEvents pulls one timestamp out of every line of every reader.
func readEvents(readers []io.Reader, unit string, utc bool, now time.Time) (*Events, error) {
	loc := time.Local
	if utc {
		loc = time.UTC
	}
	p := &parser{unit: unit, loc: loc, now: now}
	var raw []rawEvent
	var count [nFmt]int
	ev := &Events{}
	for _, r := range readers {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for sc.Scan() {
			ev.Lines++
			line := sc.Text()
			if len(line) > 4096 {
				line = line[:4096]
			}
			e, ok := p.line(line)
			if !ok {
				ev.Skipped++
				continue
			}
			count[e.f]++
			raw = append(raw, e)
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	// One input, one timestamp format: keep the majority format only.
	best := 0
	for f := 1; f < nFmt; f++ {
		if count[f] > count[best] {
			best = f
		}
	}
	ev.Format = fmtNames[best]
	ev.NoYear = best == fmtSyslog
	kept := raw[:0]
	nAbs := 0
	for _, e := range raw {
		if int(e.f) != best {
			ev.Skipped++
			continue
		}
		if e.abs {
			nAbs++
		}
		kept = append(kept, e)
	}
	raw = kept
	if len(raw) == 0 {
		ev.Loc = loc
		return ev, nil
	}
	ev.Absolute = nAbs*2 > len(raw)
	sort.Slice(raw, func(i, j int) bool {
		if raw[i].sec != raw[j].sec {
			return raw[i].sec < raw[j].sec
		}
		return raw[i].nsec < raw[j].nsec
	})
	ev.Sec0, ev.Nsec0 = raw[0].sec, raw[0].nsec
	ev.T = make([]float64, len(raw))
	allS, allMs, allUs := true, true, true
	for i, e := range raw {
		ev.T[i] = float64(e.sec-ev.Sec0) + float64(e.nsec-ev.Nsec0)*1e-9
		if e.nsec != 0 {
			allS = false
		}
		if e.nsec%1e6 != 0 {
			allMs = false
		}
		if e.nsec%1e3 != 0 {
			allUs = false
		}
	}
	switch {
	case allS:
		// Whole seconds; a coarser grid (whole minutes, hours, days) is
		// found from the common divisor of all offsets.
		g := int64(0)
		for _, e := range raw {
			g = gcd64(g, e.sec-ev.Sec0)
		}
		ev.Res = 1
		for _, step := range []int64{86400, 3600, 60} {
			if g > 0 && g%step == 0 {
				ev.Res = float64(step)
				break
			}
		}
	case allMs:
		ev.Res = 1e-3
	case allUs:
		ev.Res = 1e-6
	}
	// Zone for describing wall-clock offsets.
	ev.Loc = loc
	switch {
	case !ev.Absolute:
		ev.ZoneNote = "relative times"
	case utc:
		ev.ZoneNote = "UTC"
	case raw[0].off != noOff:
		ev.Loc = time.FixedZone("", int(raw[0].off))
		ev.ZoneNote = "zone taken from the timestamps"
	case best == fmtNum:
		ev.ZoneNote = "epoch times shown in the local zone"
	default:
		ev.ZoneNote = "timestamps carry no zone: local zone assumed"
	}
	return ev, nil
}

func gcd64(a, b int64) int64 {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
