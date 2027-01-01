# Fight reports

At the end of each round of a fight you hear one report. It starts with the
round: "Round 5." A round where nothing happened says "Round 5. No actions."

What happened to you comes first. The other fighters follow in a steady order:
group by group, front row to back, nearest first. The same words come in the
same place every round.

A short round gets a short report. A report is never under 12 words. When
there is more to say than fits, the lowest events are left out and the report
ends with how many: "2 more events." Things that happened to you are left out
last.

Your setting `report_length` (`/pref report_length short`, `normal` or `long`)
makes reports shorter or longer. It never makes one shorter than 12 words.

If your client reports its width, a narrow window gets one fact on each line,
so a braille display can read it. Reports never hold a timer or a countdown.

Chat and other text come before a report or after it, never in the middle.
When a fighter goes quiet, comes back or leaves, you hear a line about it at
once, apart from the report.

See `doc/lib/report.md`.
