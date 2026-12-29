package laws_test

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/errreport"
)

type countSink struct{ n atomic.Int64 }

func (c *countSink) Send(context.Context, errreport.Event) error { c.n.Add(1); return nil }

// ErrReportLaw: whatever mix of records is logged, logging never blocks, and each error
// record is either delivered or counted as dropped. Records below error are never sent.
type ErrReportLaw struct {
	r      *errreport.Reporter
	sink   *countSink
	log    *slog.Logger
	errors int64
}

func (l *ErrReportLaw) Given() error {
	l.sink = &countSink{}
	l.r = errreport.New(l.sink)
	l.log = slog.New(l.r.Handler(slog.NewTextHandler(io.Discard, nil)))
	return nil
}

func (l *ErrReportLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("log", lexlegis.Inputs{lexlegis.In("n", gen.Int(1, 200)), lexlegis.In("level", gen.Int(0, 3))}, func(n, level int) {
			lv := []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError}[level]
			for range n {
				l.log.Log(context.Background(), lv, "x", "err", "std/a.lua:1: y")
				if lv == slog.LevelError {
					l.errors++
				}
			}
		}),
	}
}

func (l *ErrReportLaw) Check(c *lexlegis.C) {
	l.r.Close(5 * time.Second)
	got := l.sink.n.Load() + l.r.Dropped()
	c.Verify(got == l.errors, "%d error records, but %d delivered or dropped", l.errors, got)
	l.Given() // a fresh reporter, so Check can run after any step
	l.errors = 0
}

func TestErrReportLaw(t *testing.T) { lexlegis.Run(t, func() *ErrReportLaw { return &ErrReportLaw{} }) }
