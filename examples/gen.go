//go:build ignore

// gen writes the synthetic example files. They are made, not recorded, so
// that the right answer is known exactly; the seeds are fixed, so running
//
//	go run examples/gen.go
//
// from the project root writes the same files again. What was put into
// each file is listed in examples/README.md.
package main

import (
	"bufio"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"time"
)

type line struct {
	t    float64 // seconds after the start of the file
	text string
}

func write(name string, start time.Time, lines []line, stamp func(time.Time) string) {
	sort.Slice(lines, func(i, j int) bool { return lines[i].t < lines[j].t })
	f, err := os.Create(name)
	if err != nil {
		panic(err)
	}
	w := bufio.NewWriter(f)
	for _, l := range lines {
		ts := start.Add(time.Duration(l.t * float64(time.Second)))
		fmt.Fprintf(w, l.text, stamp(ts))
		w.WriteByte('\n')
	}
	w.Flush()
	f.Close()
}

func main() {
	cet := time.FixedZone("", 3600)
	iso := func(t time.Time) string { return t.Format("2006-01-02T15:04:05.000-07:00") }
	clf := func(t time.Time) string { return t.Format("02/Jan/2006:15:04:05 -0700") }

	// --- app.log: one day of a service log -------------------------------
	// ERROR lines come from three sources:
	//   * 400 unrelated failures at random moments,
	//   * a cron job "2-59/5 * * * *" whose export fails every run, about
	//     7 s after the minute (288 lines),
	// and "cache refresh" INFO lines come from a loop that sleeps 90 s and
	// then works for about 0.4 s, so it repeats every ~90.4 s and drifts.
	{
		rng := rand.New(rand.NewSource(1))
		start := time.Date(2026, 11, 30, 0, 0, 0, 0, cet)
		const day = 86400.0
		var ls []line
		paths := []string{"/api/orders", "/api/users", "/api/search", "/api/cart", "/healthz"}
		for i := 0; i < 6000; i++ {
			ls = append(ls, line{rng.Float64() * day, fmt.Sprintf("%%s INFO  http request path=%s status=200 dur=%dms", paths[rng.Intn(len(paths))], 5+rng.Intn(120))})
		}
		for i := 0; i < 400; i++ {
			ls = append(ls, line{rng.Float64() * day, fmt.Sprintf("%%s ERROR upstream timeout path=%s after=3000ms", paths[rng.Intn(4)])})
		}
		for k := 0; k < 288; k++ {
			at := float64(k)*300 + 120 + 7 + rng.NormFloat64()*0.8
			ls = append(ls, line{at, "%s ERROR export failed: connection refused host=reports-db:5432"})
		}
		for at := 31.0; at < day; at += 90 + 0.4 + rng.NormFloat64()*0.05 {
			ls = append(ls, line{at, fmt.Sprintf("%%s INFO  cache refresh took=%dms", 380+rng.Intn(40))})
		}
		write("examples/app.log", start, ls, iso)
	}

	// --- access.log: six hours of web traffic -----------------------------
	// 9,000 organic requests from 400 addresses, busier in the middle, plus
	// one client (203.0.113.77) that polls /api/status every 37 s on its own
	// timer (started at an arbitrary second, 0.3 s jitter). Access logs only
	// resolve whole seconds.
	{
		rng := rand.New(rand.NewSource(2))
		start := time.Date(2026, 12, 1, 8, 0, 0, 0, cet)
		const span = 6 * 3600.0
		var ls []line
		urls := []string{"/", "/pricing", "/docs", "/login", "/api/items", "/static/app.js", "/static/app.css"}
		for len(ls) < 9000 {
			x := rng.Float64() * span
			if rng.Float64() > 0.6+0.4*math.Sin(math.Pi*x/span) {
				continue
			}
			ip := fmt.Sprintf("198.51.100.%d", 1+rng.Intn(250))
			if rng.Intn(3) == 0 {
				ip = fmt.Sprintf("192.0.2.%d", 1+rng.Intn(150))
			}
			ls = append(ls, line{x, fmt.Sprintf("%s - - [%%s] \"GET %s HTTP/1.1\" 200 %d", ip, urls[rng.Intn(len(urls))], 200+rng.Intn(9000))})
		}
		for at := 11.3; at < span; at += 37 {
			ls = append(ls, line{at + rng.NormFloat64()*0.3, "203.0.113.77 - - [%s] \"GET /api/status HTTP/1.1\" 200 87"})
		}
		write("examples/access.log", start, ls, clf)
	}

	// --- noise.log: nothing periodic at all --------------------------------
	// 3,000 warnings at independent random moments over one day.
	{
		rng := rand.New(rand.NewSource(3))
		start := time.Date(2026, 11, 30, 0, 0, 0, 0, cet)
		var ls []line
		for i := 0; i < 3000; i++ {
			ls = append(ls, line{rng.Float64() * 86400, fmt.Sprintf("%%s WARN  slow query took=%dms", 500+rng.Intn(4000))})
		}
		write("examples/noise.log", start, ls, iso)
	}

	// --- incident.log: no clock, but the rate jumps ------------------------
	// Random errors over 12 hours; between 04:00 and 08:00 they come four
	// times as often. Nothing repeats.
	{
		rng := rand.New(rand.NewSource(4))
		start := time.Date(2026, 11, 30, 0, 0, 0, 0, cet)
		const span = 12 * 3600.0
		var ls []line
		for len(ls) < 4000 {
			x := rng.Float64() * span
			if x > 4*3600 && x < 8*3600 || rng.Intn(4) == 0 {
				ls = append(ls, line{x, "%s ERROR 503 from payment gateway"})
			}
		}
		write("examples/incident.log", start, ls, iso)
	}

	// --- two_schedules.log: a job at :00 and :10 of every hour -------------
	// Three days of "0,10 * * * *" (144 lines), nothing else. The spacing
	// alternates 10 min / 50 min; the true period is one hour.
	{
		rng := rand.New(rand.NewSource(5))
		start := time.Date(2026, 11, 27, 0, 0, 0, 0, cet)
		var ls []line
		for h := 0; h < 72; h++ {
			for _, m := range []float64{0, 10} {
				ls = append(ls, line{float64(h)*3600 + m*60 + 3 + rng.NormFloat64()*0.5, "%s INFO  sync started"})
			}
		}
		write("examples/two_schedules.log", start, ls, iso)
	}

	// --- wobbly_loop.txt: a loop too irregular to fold ---------------------
	// 400 passes of a loop that takes 60 s on average but each pass is off
	// by 30% (one standard deviation). Plain seconds, one per line.
	{
		rng := rand.New(rand.NewSource(6))
		f, _ := os.Create("examples/wobbly_loop.txt")
		at := 0.0
		for i := 0; i < 400; i++ {
			fmt.Fprintf(f, "%.3f\n", at)
			at += 60 * math.Max(0.05, 1+rng.NormFloat64()*0.30)
		}
		f.Close()
	}

	// --- too_few.log: twelve lines ------------------------------------------
	{
		start := time.Date(2026, 11, 30, 9, 0, 0, 0, cet)
		var ls []line
		for i := 0; i < 12; i++ {
			ls = append(ls, line{float64(i) * 600, "%s INFO  nightly report sent"})
		}
		write("examples/too_few.log", start, ls, iso)
	}
}
