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
To ask how long is left in the round, type `/left`. It gives one sentence, such
as "About 4 seconds are left in this round." It is the only place time is told.

To hear a report again, type `/last`. `/last 3` gives the last three, oldest
first, and you can ask for up to 10. When a report says "2 more events. Type
/report.", type `/report` to hear the newest one in full. Both still work after
a fight ends, until your next fight begins. They are slash commands so that a
chat line starting with "last" stays chat.

Chat and other text come before a report or after it, never in the middle.
When a fighter goes quiet, comes back or leaves, you hear a line about it at
once, apart from the report.

See `doc/lib/report.md`.
