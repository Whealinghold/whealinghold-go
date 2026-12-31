package luart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The calendar help topic must follow doc/lib/calendar.md: the example year is
// longer than the shipped one and carries its own seasons, and the class map
// uses the contract's names.
func TestCalendarHelpMatchesContract(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(libRoot, "lode/help/builder/calendar.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`seasons = {`, `{ "Sixth", 120 }`, "lode/calendars/", "`origin`", "`epoch_year`"} {
		if !strings.Contains(s, want) {
			t.Errorf("calendar help lacks %q", want)
		}
	}
	for _, bad := range []string{"lode/defaults/calendar.lua", "rounding rule", `{ "Second", 60 }`, "epoch (year zero)"} {
		if strings.Contains(s, bad) {
			t.Errorf("calendar help still says %q", bad)
		}
	}
}
