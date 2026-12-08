# Example files

What is in each file, so every answer scruff gives can be checked.

## Made up (written by `go run examples/gen.go`, fixed seeds)

| File | Span | Content |
|---|---|---|
| `app.log` | 1 day | 6,000 INFO request lines at random moments. 400 ERROR "upstream timeout" lines at random moments. 288 ERROR "export failed" lines from a cron job `2-59/5 * * * *`, each 7 s after the minute, give or take 0.8 s. 956 INFO "cache refresh" lines from a loop that sleeps 90 s and works 0.4 s (give or take 0.05 s per pass); the mean pass time actually written is 90.4027 s. |
| `access.log` | 6 hours | 9,000 requests from about 400 addresses at random moments, busier in the middle. 584 requests from `203.0.113.77`, one every 37 s, give or take 0.3 s, starting 11.3 s into the file. Timestamps in whole seconds. |
| `noise.log` | 1 day | 3,000 warnings at independent random moments. Nothing repeats. |
| `incident.log` | 12 hours | 4,000 errors at random moments, four times as frequent between 04:00 and 08:00. Nothing repeats. |
| `two_schedules.log` | 3 days | A job at minute 0 and minute 10 of every hour (`0,10 * * * *`), 3 s after the minute, give or take 0.5 s. 144 lines, nothing else. |
| `wobbly_loop.txt` | 6.5 hours | 400 passes of a loop that takes 60 s on average, each pass off by 30% (one standard deviation). scruff is expected to miss this one. |
| `too_few.log` | 2 hours | 12 lines, one every 10 minutes. scruff is expected to refuse. |

## Recorded

| File | Content |
|---|---|
| `pulsar_b1509_rxte.txt` | Arrival times of 25,828 X-ray photons from the pulsar PSR B1509−58, observed by NASA's RXTE satellite on 15 January 2011 (58.5 minutes). The TIME column of `B1509_RXTE_short.fits` from the PINT test data, in seconds of mission time. The pulsar's timing model in the same directory (`J1513-5908_PKS_alldata_white.par`: F0 = 6.5972528555 Hz at MJD 55308, F1 = −6.6535e−11 Hz/s, F2 = 1.971e−21 Hz/s²) gives 6.595709 Hz on the day of the observation, a period of 151.6137 ms. |
| `curl_commits.txt` | Author timestamps (Unix seconds) of all 40,727 commits in the curl repository on 7 December 2026: `git log --format=%at`. |
| `real_loop.txt` | 480 timestamps printed by a real shell loop and 971 printed at random moments by a second process, merged and sorted. The loop's own timestamps span 121.1645 s, which makes its mean pass time 252.953 ms. |

The two commands behind `real_loop.txt`, run side by side on a Linux machine:

```
for i in $(seq 480); do date +%s.%N; sleep 0.25; done

python3 -c "
import time, random
random.seed(11)
end = time.time() + 124
while time.time() < end:
    time.sleep(random.expovariate(1/0.12))
    print('%.9f' % time.time())
"
```
