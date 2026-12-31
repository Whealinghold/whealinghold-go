package luart

import (
	"strings"
	"testing"
)

// Room:describe in both modes: brief is the title plus the exits line, the full room has a spoken exits
// sentence for 0, 1, 2 and 3 exits, and a reader never sees {visual} text or blank padding.
func TestRoomDescribe(t *testing.T) {
	for _, tc := range []struct {
		exits, want string
	}{
		{"", "There are no obvious exits."},
		{`north = "x"`, "One exit: north."},
		{`north = "x", south = "y"`, "Exits: north and south."},
		{`north = "x", south = "y", east = "z"`, "Exits: east, north and south."},
	} {
		for _, reader := range []string{"on", "off"} {
			rt, _ := a11yRT(t, map[string]string{"reader": reader},
				[2]string{"t/lane.lua", `return room { name = "Old Lane", desc = "A quiet lane.", exits = { ` + tc.exits + ` } }`},
				[2]string{"t/probe2.lua", `local Text = load_object("lode/util/text")
local P = {}
function P:full(r) return Text.wrap_for(1, r:describe(nil)) end
function P:brief(r) return Text.wrap_for(1, r:describe(nil, { brief = true })) end
return P`})
			room, probe := mustClone(t, rt, "t/lane"), mustClone(t, rt, "t/probe2")
			full, err := call(rt, probe, "full", room)
			if err != nil {
				t.Fatal(err)
			}
			brief, err := call(rt, probe, "brief", room)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(brief, "quiet") || strings.Count(brief, "\n") != 2 {
				t.Errorf("brief must be the title and the exits line: %q", brief)
			}
			if !strings.Contains(brief, "Old Lane") || !strings.Contains(full, "A quiet lane.") || strings.Contains(full, "\n\n") {
				t.Errorf("full: %q, brief: %q", full, brief)
			}
			if reader == "on" {
				full = strings.NewReplacer("{reader}", "", "{/reader}", "").Replace(full)
				brief = strings.NewReplacer("{reader}", "", "{/reader}", "").Replace(brief)
				if !strings.Contains(full, tc.want) || brief != "Old Lane.\n"+tc.want+"\n" || strings.Contains(full, "{") {
					t.Errorf("%q: want %q in %q", tc.exits, tc.want, full)
				}
			}
		}
	}
}
