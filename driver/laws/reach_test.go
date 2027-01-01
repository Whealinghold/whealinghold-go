package laws_test

import "testing"

// reachTries is how often a law may run to reach what its test needs. A random run can miss a rare
// branch, and a test that fails for want of luck is worse than none, so the law runs again (the
// tallies add up) until it has reached everything, and the test fails only if three runs did not.
// A rare branch that matters should also have a script (see MailLaw's scriptDropByTries), so that
// no run depends on luck.
const reachTries = 3

// reach runs a law, and runs it again while covered says it has not reached enough. It stops at
// once when the law itself fails.
func reach(t *testing.T, run func(), covered func() bool) {
	t.Helper()
	for i := 1; i <= reachTries; i++ {
		run()
		if t.Failed() || covered() {
			return
		}
		if i < reachTries {
			t.Logf("run %d of %d did not reach every outcome: running the law again", i, reachTries)
		}
	}
}
