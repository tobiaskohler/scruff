# scruff

**`uniq -c` tells you how often something happened. `scruff` tells you what clock is making it happen.**
Pipe in anything with timestamps; it says whether a cron job, a timer, a poller, a loop or a daily or
weekly rhythm is behind the events, and if nothing is, how faint a clock it could still have caught.
Deterministic, no AI inside, no network, one binary.

<p align="center"><img src="assets/scruff.svg" alt="scruff finds a cron job behind 42% of the errors in a day of logs, names the cron line and draws the folded pulse" width="900"></p>

```
go install github.com/tobiaskohler/scruff@latest
grep ERROR app.log | scruff
```

No Go? Take the binary for macOS, Windows or Linux from the releases page.

## What it answers

Picture a busy street where cars pass at random, and somewhere in the traffic a bus that comes every
five minutes. Standing there, you cannot see the timetable: the cars drown it out. scruff watches the
street for you and says *there is a bus, every 5 minutes, at 2 past, 7 past, 12 past, the next one
at 00:02:07*. In a log the cars are unrelated events and the bus is something automatic: a scheduled
job, a loop, another machine checking in.

So the question it answers in one command is the one that usually takes someone staring at
timestamps until they say "wait, isn't this always a few minutes past?":

* **Errors that "come at random".** Do they? `grep ERROR app.log | scruff` either names the clock
  (period, cron line, when it started, when it fires next) or tells you to stop looking for a
  scheduler.
* **Timer or load?** A round period that fires just after the minute is cron; 90.4 s that drifts
  against the wall clock is a loop that sleeps 90 s and works 0.4 s; a smooth daily swell is people.
* **Something polling us?** Requests from one client every 37 s among thousands of others.
* **For fun:** `git log --format=%at | scruff` shows the week your project works to, and how its
  working hours moved over the years.

## Three situations, run on the example files

Every block below is real output, run in this folder at a terminal (`examples/README.md` says what
was put into each file).

### Errors that come at random

`examples/app.log` is one day of a service log with 688 ERROR lines: 400 unrelated failures at random
moments and 288 from an export job (`2-59/5 * * * *`) that fails on every run.

```
$ grep ERROR examples/app.log | scruff -card | head -11
688 events over 23 h 57 min, 2026-11-30 00:01 → 2026-11-30 23:58 (UTC+01:00)
timestamps resolve 1 ms · searched periods from 84 ms to 5 h 59 min

CLOCK 1   every 5 min   measured 5 min 0.0001 s ± 371 µs
  chance of this in clock-free input: 1 in 10^1322
  sharp tick: about 290 events (42% of the input) ride on it; jitter ± 737 ms; 287 cycles
  fires at minute 2 of every 5-minute block of the hour   cron: 2-59/5 * * * *
  events land 7.1 s after the minute
  ticking through the whole input (24 of 24 time slices)
  next ticks due: 12-01 00:02:07 12-01 00:07:07 12-01 00:12:07
```

### Timer or load

The same log has a cache refresh. It is not on cron: a loop sleeps 90 s and then works for about
0.4 s. scruff sees that the period is not round, that the tick wanders, and says "loop":

```
$ grep "cache refresh" examples/app.log | scruff -card | head -12
956 events over 23 h 59 min, 2026-11-30 00:00 → 2026-11-30 23:59 (UTC+01:00)
timestamps resolve 1 ms · searched periods from 84 ms to 6 h

CLOCK 1   every 1 min 30.40319 s   ± 14.2 µs
  chance of this in clock-free input: 1 in 10^8975
  sharp tick: about 956 events (100% of the input) ride on it; jitter ± 398 ms; 955 cycles
  not a round number: consistent with a loop that waits 1 min 30 s and then spends about 403 ms
    per pass (it drifts against the wall clock, so it is not cron)
  ticking through the whole input (48 of 48 time slices)
  next ticks due: 12-01 00:00:56 12-01 00:02:26 12-01 00:03:56
  note: the tick wanders by about ± 393 ms over the input, as a loop does and a wall-clock timer
    does not; the ± on the period is how well a steady clock fits, the real pass time varies more
```

The whole log, every INFO and ERROR line mixed, as a table:

```
$ scruff -l examples/app.log

 ──────────────────────────────────────────────────────────────────────────────────────────────────
 PERIOD    ERROR   KIND   LOG10_CHANCE  EVENTS  SHARE  CRON            SCHEDULE
 90.40329  4e-05   timer  -1065.7       955     0.125                  loop: 1 min 30 s + 403 ms
 299.999   0.0012  timer  -92.9         298     0.039  2-59/5 * * * *  cron, 7.1 s after the minute
 ──────────────────────────────────────────────────────────────────────────────────────────────────
 2 clocks · source: examples/app.log · in a pipe the same columns come tab-separated
```

### Something polling us

`examples/access.log`: 9,000 requests from 400 addresses and one client polling every 37 s. Access
logs only resolve whole seconds.

```
$ scruff -card examples/access.log | head -9
9,584 events over 6 h, 2026-12-01 08:00 → 2026-12-01 13:59 (UTC+01:00)
timestamps resolve 1 s · searched periods from 2 s to 1 h 30 min

CLOCK 1   every 37 s   measured 36.9997 s ± 125 µs
  chance of this in clock-free input: 1 in 10^171
  sharp tick: about 536 events (5.6% of the input) ride on it; jitter below the timestamp
    resolution; 584 cycles
  exactly 37 s within the error: an interval timer or poller (cron cannot go below, or between,
    whole minutes)
```

That says a 37-second poller exists and roughly how many requests it makes; to find out who, run
scruff on the top talkers one at a time.

### For fun

Every commit to curl since 1999 (`git log --format=%at`, saved as `examples/curl_commits.txt`):

<p align="center"><img src="assets/commits.svg" alt="scruff on 27 years of commit times to curl: a weekly rhythm, quieter weekends, and the working hours moving over the years" width="900"></p>

Seven days, measured to a fifth of a second over 27 years; weekends are quieter; and each row of the
lower picture shows the same week folded for one slice of time.

## Pipes

Reads one event per line: files as arguments, `-i FILE`, or stdin. The timestamp may stand anywhere
in the line: ISO 8601 / RFC 3339, access-log, syslog, Unix time in s/ms/µs/ns, or plain seconds. It
also reads what the family prints: a day `yyyy-mm-dd` in the first column (hlm, bday, fixing,
eurofx), and JSON Lines by their `date`, `time` or `ts` field. `fetched_at` is never read: it is when
a tool asked its source, not when something happened.

It prints the period in seconds, one clock per line; `-l`, `-csv` and `-json` keep the period first.
At a terminal it shows the reading view instead (`-card` forces it in a pipe, `-plain` turns it off).

The ECB's closing days repeat once a year:

```
$ bday holidays 2002-01-01 2030-12-31 | scruff -l

 ────────────────────────────────────────────────────────────────────────
 PERIOD    ERROR  KIND    LOG10_CHANCE  EVENTS  SHARE  CRON  SCHEDULE
 31557948  4500   rhythm  -155.7        174     1.000        smooth cycle
 ────────────────────────────────────────────────────────────────────────
 1 clock · source: stdin · in a pipe the same columns come tab-separated
```

Test one suspected period instead of searching, which catches fainter clocks:

```
$ scruff -at 5m -l examples/app.log

 ─────────────────────────────────────────────────────────────────────────────────────────────────
 PERIOD   ERROR   KIND   LOG10_CHANCE  EVENTS  SHARE  CRON            SCHEDULE
 299.999  0.0012  timer  -92.9         298     0.039  2-59/5 * * * *  cron, 7.1 s after the minute
 ─────────────────────────────────────────────────────────────────────────────────────────────────
 1 clock · source: examples/app.log · in a pipe the same columns come tab-separated
```

The cron line, for `jq`:

```
scruff -json examples/app.log | jq -r 'select(.cron) | .cron'
```

## It says what it does not know

No clock is an answer too, with what it rules out:

```
$ scruff examples/noise.log
3,000 events over 24 h, 2026-11-30 00:00 → 2026-11-30 23:59 (UTC+01:00)
timestamps resolve 1 ms · searched periods from 84 ms to 6 h

no clock found
  the best candidate (110 ms) is what clock-free input throws up 98 times in 100: not evidence
  this rules out a sharp tick behind 2.9% of the events or more (about 88 events),
  and a smooth cycle moving 18% of them or more, anywhere in the searched range
```

Too little to go on is not "no clock":

```
$ scruff examples/too_few.log; echo "exit $?"
no answer: only 12 timestamps: with fewer than 20 events a rhythm cannot be told from chance
exit 1
```

A rate that jumps (an incident) can look like a slow rhythm; scruff warns and stays away from
periods it cannot separate from the jump:

```
$ scruff examples/incident.log
scruff: the event rate is not steady (the busiest eighth of the span holds 1,019 events, the quietest 238): slow rhythms cannot be told from that drift, so periods above 44 min 56 s were not searched (-max overrides)
4,000 events over 11 h 59 min, 2026-11-30 00:00 → 2026-11-30 11:59 (UTC+01:00)
timestamps resolve 1 ms · searched periods from 42 ms to 44 min 56 s
1 warning on stderr

no clock found
  the best candidate (192 ms) is what clock-free input throws up 100 times in 100: not evidence
  this rules out a sharp tick behind 2.6% of the events or more (about 102 events),
  and a smooth cycle moving 15% of them or more, anywhere in the searched range
```

Exit status: 0 a clock was found, 1 none (or the input cannot tell), 2 wrong usage.

## How it works

In 1967 Jocelyn Bell noticed "a bit of scruff" on a radio telescope's chart paper that came back
every 1.337 seconds: the first pulsar. Finding a faint, perfectly regular tick in a stream of random
arrivals has been routine in X-ray astronomy ever since, where the events are single photons and most
of them are background. A log is the same kind of object, and scruff runs the textbook search on it:

1. bin the arrival times and take the power spectrum (FFT);
2. divide out the noise floor with a running median, so bursts and a drifting rate do not pose as
   long periods ("red-noise whitening");
3. add up the power at f, 2f, 3f ... for every trial frequency ("harmonic summing": a sharp tick
   spreads its power over many harmonics);
4. keep the lowest frequency whose comb of harmonics is complete and refine it on the exact,
   unbinned times;
5. **fold**: wrap all events around the period. The profile on top and the same fold slice by slice
   below it are the standard diagnostic plot of a pulsar candidate.

The chance it prints is that of the best of all frequencies searched, so it already pays for the
size of the search. The same code finds a real pulsar in NASA data (below).

## Tested against known answers

| input | known answer | scruff |
|---|---|---|
| 25,828 X-ray photons from pulsar B1509−58 (NASA RXTE, 15 Jan 2011) | 151.6137 ms (published timing model) | 151.6044 ms; the 0.006% is the Earth's Doppler shift, which scruff does not remove |
| a real `sleep 0.25` shell loop among 971 random events | 252.953 ms mean pass time | 253.008 ms, "waits 250 ms and spends about 3 ms per pass" |
| 40,727 curl commit times, 1999–2026 | 7 days | 604,799.8 s ± 0.3 s |
| `app.log` errors: cron `2-59/5 * * * *` | 300 s, that cron line | 300.0001 s, `2-59/5 * * * *`, 7.1 s after the minute |
| `app.log` cache lines: loop, 90.4027 s | not cron | 90.4032 s, a loop, wanders |
| `access.log`: poller every 37 s | 37 s, not cron | 36.9997 s ± 0.0001 s, an interval timer |
| `two_schedules.log`: `0,10 * * * *` | 1 h, that cron line | 1 h, `0,10 * * * *` |
| `noise.log`, `incident.log`: nothing periodic | no clock | no clock (and a warning about the jump) |
| `too_few.log`: 12 lines | no answer | refuses, exit 1 |
| `wobbly_loop.txt`: a loop off by 30% each pass | 60 s | **missed** |

`scruff -selftest` simulates 3,700 inputs with a known answer. In short: 1 false clock in 2,200
inputs without one; a 5-minute timer found every time at 5% of the events, 81% at 3%, 24% at 2%, never
at 1%; with `-at 5m`, 93% at 2% and 17% at 1%. The full scorecard is in [GUIDE.md](GUIDE.md#scorecard).

## Where it fails

* **Faint clocks.** Below about 2–3% of the events a timer is lost in a few thousand events. Every run
  prints the limit for its own input; `-at` gets about twice as deep for one suspected period.
* **Irregular loops.** At 20% timing noise per pass a lone loop no longer folds; scruff then reports
  the events as evenly spaced. At 30% it sees nothing, and among other events such a loop is missed.
* **Two clocks at once.** The weaker one is missed in a third of the cases and sometimes reported at
  half or a third of its period.
* **Slow rhythms.** A period needs 4 cycles in the input, 16 when the rate jumps.
* **Cron lines are readings, not proof.** An interval timer started on the minute looks the same.
* **Daylight saving.** Schedules are read in one fixed offset.
* **Who.** It finds a clock, not a name: filter by host, client or message first.

## For AI assistants

`scruff mcp` is an MCP server with `find_clocks` and `check_period`. An assistant debugging an
incident passes the log path or the lines; when `cron` is set it searches crontabs, systemd timers
and Kubernetes CronJobs for that schedule; when `wander_seconds` is above zero it looks for a loop
instead; when the status is `no_clock` it stops hunting for a scheduler; and it checks
`next_expected` before acting. The instructions tell it to quote the chance and the detection limit
and never to present a cron reading as proof.

```json
{ "mcpServers": { "scruff": { "command": "scruff", "args": ["mcp"] } } }
```

## More

* [GUIDE.md](GUIDE.md): every flag, input formats, output columns and JSON fields, the method in
  detail, all test results with their full output, MCP, limits
* `scruff -man`: the manual page
* `scruff -selftest`: re-measure the scorecard on your machine
* [examples/README.md](examples/README.md): what is in each example file and where the recorded
  ones come from

Want to contribute? The most useful thing is a log where you know the clock and scruff gets it wrong.

Apache-2.0. The pulsar data is NASA's (RXTE), taken from the PINT test suite; the commit times are
curl's public history.

Made with the friendly help of Claude.
