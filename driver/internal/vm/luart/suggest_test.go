package luart

import "testing"

// A set of names built from a game's spec can hold a key that is not a string (a month named {} is
// refused later, but the remove check runs first). The hint must skip it, not raise. The calendar
// config law found this with seed 4119969931604290390.
func TestSuggestSkipsKeysThatAreNotStrings(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	for src, want := range map[string]string{
		`return load_object("lode/util/suggest").hint("Nothin", { [{}] = true, [7] = true, Nothing = true })`: " (did you mean 'Nothing'?)",
		`return load_object("lode/util/suggest").hint("Nothing", { [{}] = true })`:                            "",
	} {
		if got := h.ev(src); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
}
