package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// options are the flags of one call.
type options struct {
	n          int
	one        bool
	minText    string
	maxText    string
	atText     string
	alpha      float64
	utc        bool
	unit       string
	long, csv  bool
	json       bool
	card       bool
	plain      bool
	quiet      bool
	color      bool
	listIn     string
	selftest   bool
	man, ver   bool
	minP, maxP float64
	at         float64
	positional []string
}

const usage = `scruff - find the clocks hiding in a stream of timestamps

usage:
  grep ERROR app.log | scruff             is something firing these on a timer?
  scruff access.log                       any line with a timestamp, the usual formats
  scruff -at 5m app.log                   test one period: is there a 5-minute clock?
  git log --format=%at | scruff -utc      the rhythm of a repository
  fixing -index ESTR | scruff             days from a sibling tool (first column, or "date")
  scruff mcp                              MCP server on stdin/stdout, for AI assistants

search:
  -min DUR    shortest period to look for (500ms, 10s, 2m, or seconds);
              default: twice what the timestamps resolve
  -max DUR    longest period; default: a quarter of the span (a sixteenth when
              the event rate drifts a lot)
  -at DUR     test this one period instead of searching
  -n N        report at most N clocks (default 3)
  -1          only the strongest clock
  -alpha P    tolerated chance of reporting a clock that is not there (default 0.001)
  -utc        read timestamps without a zone as UTC; describe schedules in UTC
  -unit U     unit of plain numbers: auto (default), s, ms, us, ns

output (default: the period in seconds, one clock per line; at a terminal the reading view):
  -l          columns: period error kind chance events share cron schedule
              (tab separated; an aligned table on a terminal)
  -csv        the same columns as CSV with a header row
  -json       one JSON object per clock, with the folded profile and what was searched
  -card       the reading view with the fold picture, even when piped
  -plain      one period per line, even on a terminal
  -q          no notes on stderr
  -color      colours even when piped (set NO_COLOR to switch them off)

  -i FILE     read FILE, - for stdin (files may also be given as arguments)
  -selftest   simulate inputs with known answers and print the scorecard (a few minutes)
  -man        print the manual page:  scruff -man > scruff.1 && man ./scruff.1
  -version    print version

Method: the pulsar search of X-ray astronomy. Reads only what it is given; no network, no AI.
`

const usageLine = "usage: scruff [flags] [file ...]   (scruff -h for help)"

// parseFlags reads the flags. Flags may stand before and after the files.
// It returns the exit status when the call ends here.
func parseFlags(args []string, stderr io.Writer, o *options) (int, bool) {
	fs := flag.NewFlagSet("scruff", flag.ContinueOnError)
	flagReport(fs, stderr, usageLine, func() { fmt.Fprint(stderr, usage) })
	fs.IntVar(&o.n, "n", 3, "")
	fs.BoolVar(&o.one, "1", false, "")
	fs.StringVar(&o.minText, "min", "", "")
	fs.StringVar(&o.maxText, "max", "", "")
	fs.StringVar(&o.atText, "at", "", "")
	fs.Float64Var(&o.alpha, "alpha", 1e-3, "")
	fs.BoolVar(&o.utc, "utc", false, "")
	fs.StringVar(&o.unit, "unit", "auto", "")
	fs.BoolVar(&o.long, "l", false, "")
	fs.BoolVar(&o.csv, "csv", false, "")
	fs.BoolVar(&o.json, "json", false, "")
	fs.BoolVar(&o.card, "card", false, "")
	fs.BoolVar(&o.plain, "plain", false, "")
	fs.BoolVar(&o.quiet, "q", false, "")
	fs.BoolVar(&o.color, "color", false, "")
	fs.StringVar(&o.listIn, "i", "", "")
	fs.BoolVar(&o.selftest, "selftest", false, "")
	fs.BoolVar(&o.man, "man", false, "")
	fs.BoolVar(&o.ver, "version", false, "")
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0, true
			}
			return 2, true
		}
		if fs.NArg() == 0 {
			break
		}
		o.positional = append(o.positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	return 0, false
}

// check validates the flags; the error is a usage error.
func (o *options) check() error {
	formats := 0
	for _, b := range []bool{o.long, o.csv, o.json, o.card, o.plain} {
		if b {
			formats++
		}
	}
	if formats > 1 {
		return errors.New("use only one of -l, -csv, -json, -card, -plain")
	}
	switch o.unit {
	case "auto", "s", "ms", "us", "ns":
	default:
		return fmt.Errorf("-unit %q: auto, s, ms, us or ns", o.unit)
	}
	if o.alpha <= 0 || o.alpha >= 1 {
		return fmt.Errorf("-alpha %g: a chance between 0 and 1, e.g. 0.001", o.alpha)
	}
	if o.n < 1 {
		return fmt.Errorf("-n %d: at least 1", o.n)
	}
	if o.one {
		o.n = 1
	}
	var err error
	if o.minP, err = parsePeriod("-min", o.minText); err != nil {
		return err
	}
	if o.maxP, err = parsePeriod("-max", o.maxText); err != nil {
		return err
	}
	if o.at, err = parsePeriod("-at", o.atText); err != nil {
		return err
	}
	if o.minP > 0 && o.maxP > 0 && o.minP >= o.maxP {
		return fmt.Errorf("-min %s is not below -max %s", o.minText, o.maxText)
	}
	return nil
}

// parsePeriod reads a duration as Go writes it (90s, 5m, 1h30m, 250ms) or
// plain seconds (300, 0.25). Days: 24h, 168h.
func parsePeriod(flagName, s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		var d time.Duration
		if d, err = time.ParseDuration(s); err != nil {
			return 0, fmt.Errorf("%s %q: a period such as 250ms, 90s, 5m, 1h or plain seconds", flagName, s)
		}
		v = d.Seconds()
	}
	if v <= 0 {
		return 0, fmt.Errorf("%s %q: must be longer than zero", flagName, s)
	}
	return v, nil
}
