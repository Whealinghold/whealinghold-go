-- Shipped calendar: Gregorian layout, second 0 is 1970-01-01 (Thursday) 00:00:00. A plain table.
-- Do not edit: an upgrade replaces this file. See doc/lib/calendar.md.
return {
  epoch_year = 1970,
  epoch_weekday = 4,
  week = { "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday" },
  months = {
    { "January", 31 }, { "February", 28, leap = 29 }, { "March", 31 }, { "April", 30 },
    { "May", 31 }, { "June", 30 }, { "July", 31 }, { "August", 31 },
    { "September", 30 }, { "October", 31 }, { "November", 30 }, { "December", 31 },
  },
  leap = { every = 4, except = 100, unless = 400 },
  seasons = { { "spring", 3 }, { "summer", 6 }, { "autumn", 9 }, { "winter", 12 } },
  dayparts = {
    { "night", 0 }, { "early morning", 5 }, { "morning", 8 },
    { "afternoon", 12 }, { "evening", 17 }, { "night", 21 },
  },
}
