package render

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The accessibility tag lint (ADR 0004, doc/lib/conventions.md): a {visual} block hides
// from screen-reader players, so one that carries information needs a {reader} twin.
// shortcut: "near" means within 3 lines, not the same string; tighten when false passes appear.
// A line that ends in the comment `-- a11y:decorative` is exempt (pure decoration, no content).
const lintWindow = 3

// visualWithoutReader returns the 1-based lines of src that open {visual} with no {reader}
// within lintWindow lines and no decorative waiver.
func visualWithoutReader(src string) []int {
	lines := strings.Split(src, "\n")
	var bad []int
	for i, l := range lines {
		if !strings.Contains(l, "{visual}") || strings.Contains(l, "a11y:decorative") {
			continue
		}
		near := false
		for j := max(0, i-lintWindow); j <= min(len(lines)-1, i+lintWindow); j++ {
			near = near || strings.Contains(lines[j], "{reader}")
		}
		if !near {
			bad = append(bad, i+1)
		}
	}
	return bad
}

func TestVisualWithoutReaderRule(t *testing.T) {
	for name, tc := range map[string]struct {
		src  string
		want int
	}{
		"twin on the same line": {`"{visual}[map]{/visual}{reader}no map{/reader}"`, 0},
		"twin on the next line": {"x = \"{visual}[=]{/visual}\"\ny = \"{reader}a room{/reader}\"", 0},
		"no twin":               {"a\nb\nc\nd\ne\nx = \"{visual}[=]{/visual}\"\nf\ng\nh\ni\n{reader}far{/reader}", 1},
		"decorative waiver":     {`"{visual}-----{/visual}" -- a11y:decorative`, 0},
		"reader only":           {`"{reader}spoken{/reader}"`, 0},
	} {
		if got := visualWithoutReader(tc.src); len(got) != tc.want {
			t.Errorf("%s: flagged %v, want %d", name, got, tc.want)
		}
	}
}

func TestLibVisualBlocksHaveReaderTwins(t *testing.T) {
	root := filepath.Join("..", "..", "..", "lib")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".lua" {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, n := range visualWithoutReader(string(b)) {
			t.Errorf("%s:%d: {visual} without a nearby {reader} (add one, or end the line with -- a11y:decorative)", path, n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
