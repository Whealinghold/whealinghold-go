package luart

import (
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"strings"
)

// A naive reference model of calendar arithmetic (doc/lib/calendar.md). It loops over years and
// months, so it shares no idea with the closed-form leap counting in lode/util/calendar.lua. The
// table tests and the laws use the same model.

type modelMonth struct {
	name       string
	days, leap int
}

type modelCal struct {
	epochYear, epochWeekday int64
	hours, minutes, seconds int64
	week                    []string
	months                  []modelMonth
	every, except, unless   int64 // every == 0: no leap rule
}

type modelFields struct {
	year, month, day, hour, minute, second, weekday int64
}

func (c modelCal) daySecs() int64 { return c.hours * c.minutes * c.seconds }

func (c modelCal) isLeap(y int64) bool {
	if c.every == 0 || y%c.every != 0 {
		return false
	}
	if c.except == 0 || y%c.except != 0 {
		return true
	}
	return c.unless != 0 && y%c.unless == 0
}

func (c modelCal) monthDays(y int64, m int) int64 {
	if c.isLeap(y) {
		return int64(c.months[m].leap)
	}
	return int64(c.months[m].days)
}

func (c modelCal) yearDays(y int64) int64 {
	var n int64
	for m := range c.months {
		n += c.monthDays(y, m)
	}
	return n
}

func (c modelCal) fields(s int64) modelFields {
	days, sod := s/c.daySecs(), s%c.daySecs()
	f := modelFields{}
	if len(c.week) > 0 {
		f.weekday = (c.epochWeekday-1+days)%int64(len(c.week)) + 1
	}
	y := c.epochYear
	for days >= c.yearDays(y) {
		days -= c.yearDays(y)
		y++
	}
	f.year = y
	m := 0
	for days >= c.monthDays(y, m) {
		days -= c.monthDays(y, m)
		m++
	}
	f.month, f.day = int64(m+1), days+1
	hs := c.minutes * c.seconds
	f.hour, f.minute, f.second = sod/hs, sod%hs/c.seconds, sod%c.seconds
	return f
}

func (c modelCal) toSeconds(f modelFields) int64 {
	var days int64
	for y := c.epochYear; y < f.year; y++ {
		days += c.yearDays(y)
	}
	for m := range int(f.month) - 1 {
		days += c.monthDays(f.year, m)
	}
	days += f.day - 1
	return days*c.daySecs() + f.hour*c.minutes*c.seconds + f.minute*c.seconds + f.second
}

// standardModel is the Gregorian layout of lode/calendars/standard.lua, with a chosen epoch year
// (the shipped one is 1970).
func standardModel(epochYear int64) modelCal {
	names := []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
	days := []int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	c := modelCal{epochYear: epochYear, epochWeekday: 4, hours: 24, minutes: 60, seconds: 60, every: 4, except: 100, unless: 400,
		week: []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}}
	for i, n := range names {
		leap := days[i]
		if i == 1 {
			leap = 29
		}
		c.months = append(c.months, modelMonth{n, days[i], leap})
	}
	return c
}

// randomModel makes a hostile but valid calendar: odd months, a random leap rule, a odd day.
func randomModel(r *rand.Rand) modelCal {
	c := modelCal{epochYear: int64(r.Intn(3000)), hours: int64(1 + r.Intn(30)), minutes: int64(1 + r.Intn(60)), seconds: int64(1 + r.Intn(60))}
	for i := r.Intn(9); i > 0; i-- {
		c.week = append(c.week, fmt.Sprintf("D%d", len(c.week)+1))
	}
	c.epochWeekday = 1
	if n := len(c.week); n > 0 {
		c.epochWeekday = int64(1 + r.Intn(n))
	}
	if r.Intn(4) > 0 {
		c.every = int64(1 + r.Intn(12))
		if r.Intn(2) == 0 {
			c.except = int64(1 + r.Intn(40))
			if r.Intn(2) == 0 {
				c.unless = int64(1 + r.Intn(200))
			}
		}
	}
	for i, n := 0, 1+r.Intn(14); i < n; i++ {
		m := modelMonth{name: fmt.Sprintf("M%d", i+1), days: 1 + r.Intn(40)}
		m.leap = m.days
		if c.every != 0 && r.Intn(2) == 0 {
			m.leap = 1 + r.Intn(40)
		}
		c.months = append(c.months, m)
	}
	// the leap extra may not exceed an ordinary year
	var ord, leap int
	for _, m := range c.months {
		ord += m.days
		leap += m.leap
	}
	if leap-ord > ord {
		for i := range c.months {
			c.months[i].leap = c.months[i].days
		}
	}
	return c
}

// lua renders the calendar as a Lua spec table.
func (c modelCal) lua() string {
	var b strings.Builder
	fmt.Fprintf(&b, "{ epoch_year = %d, epoch_weekday = %d, day = { %d, %d, %d }, week = {", c.epochYear, c.epochWeekday, c.hours, c.minutes, c.seconds)
	for _, w := range c.week {
		fmt.Fprintf(&b, " %q,", w)
	}
	b.WriteString(" }, months = {")
	for _, m := range c.months {
		if c.every != 0 && m.leap != m.days {
			fmt.Fprintf(&b, " { %q, %d, leap = %d },", m.name, m.days, m.leap)
		} else {
			fmt.Fprintf(&b, " { %q, %d },", m.name, m.days)
		}
	}
	b.WriteString(" },")
	if c.every == 0 {
		b.WriteString(" leap = false }")
	} else {
		fmt.Fprintf(&b, " leap = { every = %d", c.every)
		if c.except != 0 {
			fmt.Fprintf(&b, ", except = %d", c.except)
			if c.unless != 0 {
				fmt.Fprintf(&b, ", unless = %d", c.unless)
			}
		}
		b.WriteString(" } }")
	}
	return b.String()
}
