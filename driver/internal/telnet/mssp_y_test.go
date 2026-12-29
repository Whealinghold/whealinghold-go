package telnet

import (
	"strings"
	"testing"
)

func TestMSSPKeepsLatinSmallYDiaeresis(t *testing.T) {
	if b := MSSP([]MSSPVar{{"NAME", "Caf\u00e9 J\u00ff"}}); !strings.Contains(string(b), "J\u00ff") {
		t.Fatalf("lost y-diaeresis: %q", b)
	}
}
