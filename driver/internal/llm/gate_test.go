package llm

import (
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func testGate(t *testing.T, mut func(*Config)) (*Gate, *clock) {
	t.Helper()
	cfg, err := parse(goodCfg)
	if err != nil {
		t.Fatal(err)
	}
	if mut != nil {
		mut(cfg)
	}
	c := &clock{time.Date(2026, 1, 1, 23, 59, 0, 0, time.UTC)}
	return NewGate(cfg, c.now), c
}

func TestGateBudget(t *testing.T) {
	g, clk := testGate(t, nil)
	r1, code := g.Admit("chat", "u", "f", 600)
	if code != "" {
		t.Fatal(code)
	}
	if _, code := g.Admit("chat", "u", "f", 500); code != vm.LLMBudget {
		t.Fatalf("over budget: %q", code)
	}
	g.Settle(r1, 100) // the call cost less than reserved
	if _, code := g.Admit("chat", "u", "f", 800); code != "" {
		t.Fatalf("after settle down: %q", code)
	}
	if _, used := g.Snapshot(); used != 900 {
		t.Fatalf("used %d", used)
	}
	g.Settle(r1, 5000) // a second settle is ignored
	if _, used := g.Snapshot(); used != 900 {
		t.Fatalf("double settle: %d", used)
	}
	clk.t = clk.t.Add(2 * time.Minute) // past UTC midnight
	if p, used := g.Snapshot(); used != 0 || p != 1 {
		t.Fatalf("after midnight pending=%d used=%d", p, used)
	}
}

func TestGateSettleOvershootAndRelease(t *testing.T) {
	g, _ := testGate(t, nil)
	r, _ := g.Admit("chat", "u", "f", 100)
	g.Settle(r, 150)
	if _, used := g.Snapshot(); used != 150 {
		t.Fatalf("overshoot %d", used)
	}
	r, _ = g.Admit("chat", "u", "f", 100)
	g.Release(r)
	if p, used := g.Snapshot(); used != 150 || p != 0 {
		t.Fatalf("release: pending=%d used=%d", p, used)
	}
}

func TestGateAliasBudgetAndUnknown(t *testing.T) {
	g, _ := testGate(t, func(c *Config) {
		a := c.Aliases["chat"]
		a.DailyTokens = 100
		c.Aliases["chat"] = a
	})
	if _, code := g.Admit("chat", "u", "f", 101); code != vm.LLMBudget {
		t.Fatalf("alias budget: %q", code)
	}
	if _, code := g.Admit("nope", "u", "f", 1); code != vm.LLMBadRequest {
		t.Fatalf("unknown alias: %q", code)
	}
}

func TestGatePoolSlots(t *testing.T) {
	g, _ := testGate(t, func(c *Config) {
		c.Concurrency, c.Queue = 1, 1
		c.G = Rate{1000, time.Second}
		c.User = c.G
		c.File = c.G
	})
	r1, _ := g.Admit("chat", "u", "f", 1)
	if _, code := g.Admit("chat", "u", "f", 1); code != "" {
		t.Fatal(code)
	}
	if _, code := g.Admit("chat", "u", "f", 1); code != vm.LLMBusy {
		t.Fatalf("pool full: %q", code)
	}
	g.Release(r1)
	if _, code := g.Admit("chat", "u", "f", 1); code != "" {
		t.Fatalf("after release: %q", code)
	}
}

func TestGateRates(t *testing.T) {
	g, clk := testGate(t, func(c *Config) {
		c.Concurrency, c.Queue = 32, 256
		c.User, c.File, c.G = Rate{2, time.Minute}, Rate{3, time.Minute}, Rate{100, time.Minute}
	})
	adm := func(user, file string) vm.LLMError { _, code := g.Admit("chat", user, file, 1); return code }
	adm("a", "f1")
	adm("a", "f1")
	if adm("a", "f1") != vm.LLMRate {
		t.Error("per-user limit")
	}
	if adm("b", "f1") != "" {
		t.Error("another user, same file, third call of the file")
	}
	if adm("c", "f1") != vm.LLMRate { // varying the user does not beat the file limit
		t.Error("per-file limit")
	}
	clk.t = clk.t.Add(30 * time.Second) // refills 1 per user, 1.5 per file
	if adm("a", "f1") != "" {
		t.Error("refill")
	}
}

func TestGateBucketEviction(t *testing.T) {
	g, _ := testGate(t, func(c *Config) {
		c.Concurrency, c.Queue = 32, 256
		c.G = Rate{100000, time.Second}
		c.User, c.File = c.G, c.G
	})
	for i := range maxBuckets * 3 {
		r, code := g.Admit("chat", string(rune('A'+i%50))+string(rune(i)), "f", 1)
		if code != "" {
			t.Fatal(code)
		}
		g.Release(r)
	}
	if len(g.llm.users) > maxBuckets {
		t.Fatalf("%d user buckets", len(g.llm.users))
	}
}
