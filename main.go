// scruff - find the clocks hiding in a stream of timestamps.
//
// It is the pulsar search of X-ray astronomy pointed at log files: bin the
// arrival times, take the power spectrum, divide out the noise floor, sum
// harmonics, and fold the events at the best period to see the pulse.
// Deterministic: no network, no cache, no AI; the same input gives the same
// output.
package main

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
)

const version = "0.1.0"

//go:embed scruff.1
var manPage string

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// stdoutTerminal tells whether stdout is a terminal; a variable so that
// tests can see what a person sees.
var stdoutTerminal = func(w io.Writer) bool { return isTerminal(w) }

// clock is the time "now" (only used to give syslog stamps, which carry no
// year, the most recent past year); a variable so tests are repeatable.
var clock = time.Now

// run is main without the process around it, so tests can call it.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	args = trimArgs(args)
	if len(args) > 0 && args[0] == "mcp" {
		runMCP(stdin, stdout, stderr)
		return 0
	}
	var o options
	if code, done := parseFlags(args, stderr, &o); done {
		return code
	}
	switch {
	case o.man:
		fmt.Fprint(stdout, manPage)
		return 0
	case o.ver:
		fmt.Fprintln(stdout, "scruff", version)
		return 0
	}
	bad := func(err error) int {
		fmt.Fprintln(stderr, "scruff:", err)
		fmt.Fprintln(stderr, usageLine)
		return 2
	}
	if err := o.check(); err != nil {
		return bad(err)
	}
	if o.selftest {
		return selftest(stdout)
	}
	note := noteTo(stderr, "scruff", o.quiet)

	// Inputs: files named as arguments or with -i ("-" is stdin); with
	// none, stdin, unless it is a terminal (then the usage).
	names := append([]string{}, o.positional...)
	if o.listIn != "" {
		names = append(names, o.listIn)
	}
	var readers []io.Reader
	var shown []string
	if len(names) == 0 {
		if isTerminal(stdin) {
			fmt.Fprint(stderr, usage)
			return 2
		}
		names = []string{"-"}
	}
	for _, name := range names {
		if name == "-" {
			readers = append(readers, stdin)
			shown = append(shown, "stdin")
			continue
		}
		f, err := os.Open(name)
		if err != nil {
			fmt.Fprintln(stderr, "scruff:", err)
			return 2
		}
		defer f.Close()
		readers = append(readers, f)
		shown = append(shown, name)
	}

	ev, err := readEvents(readers, o.unit, o.utc, clock())
	if err != nil {
		fmt.Fprintln(stderr, "scruff:", err)
		return 2
	}
	res := analyze(ev, Options{MinPeriod: o.minP, MaxPeriod: o.maxP, Alpha: o.alpha, MaxClocks: o.n, At: o.at})
	res.Query = strings.Join(shown, " ")
	return printResult(stdout, o, res, note)
}

func isTerminal(x any) bool {
	f, ok := x.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// trimArgs drops spaces around each argument (copied from lei). A German
// Mac keyboard types a no-break space with Option+Space, easily hit next to
// "|"; the shell keeps it inside the word.
func trimArgs(args []string) []string {
	var out []string
	for _, a := range args {
		if t := strings.TrimFunc(a, unicode.IsSpace); t != "" || a == "" {
			out = append(out, t)
		}
	}
	return out
}
