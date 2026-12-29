package loop

import (
	"strings"
	"testing"
)

func TestBoundMSSPCutsAtRuneAndDedups(t *testing.T) {
	x := strings.Repeat("X", maxMSSPName)
	got := boundMSSP(map[string]string{
		x + "a": "1", x + "b": "2",
		"U": strings.Repeat("é", maxMSSPValue), // 2-byte runes, odd cut point would split
	})
	if len(got) != 2 {
		t.Fatalf("want 2 vars, got %v", got)
	}
	for _, v := range got {
		if strings.ContainsRune(v.Value, 0xFFFD) || strings.ContainsRune(v.Name, 0xFFFD) {
			t.Fatalf("split rune: %q", v)
		}
	}
}
