-- Shipped calendar: 12 months of 30 days, no leap years, the standard week. A plain table.
-- Do not edit: an upgrade replaces this file. See doc/lib/calendar.md.
return {
  epoch_year = 1,
  week = { "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday" },
  months = {
    { "First", 30 }, { "Second", 30 }, { "Third", 30 }, { "Fourth", 30 },
    { "Fifth", 30 }, { "Sixth", 30 }, { "Seventh", 30 }, { "Eighth", 30 },
    { "Ninth", 30 }, { "Tenth", 30 }, { "Eleventh", 30 }, { "Twelfth", 30 },
  },
}
