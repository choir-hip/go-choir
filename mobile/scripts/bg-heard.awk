# Judges the background window from shared code's `radio: heard <n> s of the entry on air, block <b>` lines (radio-runtime.ts noteHeard: a heartbeat written while the deck plays and the position moved) in the simulator's log stream,
# whose lines start "YYYY-MM-DD HH:MM:SS.mmm" in the Mac's LOCAL time.
#   awk -v from="YYYY-MM-DD HH:MM:SS" -v to="YYYY-MM-DD HH:MM:SS" -v gap=45 -f bg-heard.awk <log stream file>
# `from` and `to` are local marks taken when the app left the front and when the window ended (never UTC: the stream is not). Prints one line: `pass|fail lines=<n> maxgap=<s, one decimal>`.
# Pass: at least one line in the window, and no gap over `gap` seconds between two consecutive lines, from the window's start to the first line, or from the last line to the window's end. The numbers in the lines are not read.
function secs(d, t,   y, m, dd, a, h) {                     # seconds since a fixed day, for a date and a HH:MM:SS(.mmm) time
  split(d, a, "-"); y = a[1] + 0; m = a[2] + 0; dd = a[3] + 0
  if (m <= 2) { y--; m += 12 }
  h = 365 * y + int(y / 4) - int(y / 100) + int(y / 400) + int((153 * (m - 3) + 2) / 5) + dd
  split(t, a, ":"); return h * 86400 + a[1] * 3600 + a[2] * 60 + a[3]
}
BEGIN { split(from, f, " "); split(to, e, " "); lo = secs(f[1], f[2]); hi = secs(e[1], e[2]); n = 0; maxgap = 0; pt = lo }
/console\] radio: heard [0-9]+ s of the entry on air, block / {
  t = secs($1, $2); if (t < lo || t > hi) next
  if (t - pt > maxgap) maxgap = t - pt
  n++; pt = t
}
END { if (hi - pt > maxgap) maxgap = hi - pt; printf "%s lines=%d maxgap=%.1f\n", (n > 0 && maxgap <= gap) ? "pass" : "fail", n, maxgap }
