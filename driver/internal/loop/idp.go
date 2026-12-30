package loop

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/Whealinghold/whealinghold-go/driver/internal/idp"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

var errNoIdP = errors.New("identity providers are not configured")

// IdPProviders is idp_providers (vm.IdPHost).
func (g *game) IdPProviders() []vm.IdPProvider {
	if g.cfg.IdP == nil {
		return nil
	}
	var out []vm.IdPProvider
	for _, p := range g.cfg.IdP.Providers() {
		out = append(out, vm.IdPProvider{Name: p.Name, Kind: string(p.Kind)})
	}
	return out
}

// admitIdP takes a slot for a call on a connection. The caps are in the service; a
// refusal is raised to the lib as a fixed sentence.
func (g *game) admitIdP(provider string, kind idp.Kind, conn vm.ConnID, caller string) (*idp.Flow, error) {
	if g.cfg.IdP == nil || g.idpPool == nil {
		return nil, errNoIdP
	}
	cl, ok := g.conns[conn]
	if !ok {
		return nil, errNoConn
	}
	f, err := g.cfg.IdP.Admit(g.ctx, provider, kind, int64(conn), cl.conn.IP(), caller)
	if errors.Is(err, idp.ErrBusy) {
		g.cfg.Metrics.Limits.Add(1, "idp")
	}
	return f, err
}

// runIdP runs work in its own goroutine, which Run waits for at shutdown. A panic
// becomes a generic failure: the job may hold a password.
func (g *game) runIdP(f *idp.Flow, keep bool, work func() (any, idp.Code), deliver func(any, idp.Code) error) {
	g.idpPool.Go(func() {
		res, code := g.safeIdP(work)
		outcome := string(code)
		if code == "" {
			outcome = "ok"
		}
		if !keep || code != "" { // a begun sign-in stays in the table until idp_wait ends it
			f.Done(outcome)
		}
		select {
		case g.loaded <- func() error {
			if _, ok := g.conns[vm.ConnID(f.Conn)]; !ok { // the connection closed: no callback
				return nil
			}
			return deliver(res, code)
		}:
		case <-g.ctx.Done():
		}
	})
}

func (g *game) safeIdP(work func() (any, idp.Code)) (res any, code idp.Code) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("idp panicked", "type", fmt.Sprintf("%T", p))
			res, code = nil, idp.Unavailable
		}
	}()
	return work()
}

func vmCode(c idp.Code) vm.IdPError { return vm.IdPError(c) }

// IdPBegin is idp_begin (vm.IdPHost). The flow stays in the table, owned by the caller
// file, until idp_wait finishes it, it expires, or the connection closes.
func (g *game) IdPBegin(provider string, conn vm.ConnID, caller string, done func(vm.IdPInfo, vm.IdPError) error) error {
	f, err := g.admitIdP(provider, idp.KindOIDC, conn, caller)
	if err != nil {
		return err
	}
	svc := g.cfg.IdP
	g.runIdP(f, true, func() (any, idp.Code) {
		info, code := svc.Begin(f)
		return info, code
	}, func(res any, code idp.Code) error {
		info, _ := res.(idp.Info)
		return done(vm.IdPInfo{URL: info.URL, Code: info.Code, Ticket: info.Ticket, ExpiresIn: info.ExpiresIn}, vmCode(code))
	})
	return nil
}

// IdPWait is idp_wait (vm.IdPHost).
func (g *game) IdPWait(ticket, caller string, done func(vm.IdPClaims, vm.IdPError) error) error {
	if g.cfg.IdP == nil || g.idpPool == nil {
		return errNoIdP
	}
	f, err := g.cfg.IdP.Claim(ticket, caller)
	if err != nil {
		return err
	}
	g.runIdP(f, false, func() (any, idp.Code) { return g.cfg.IdP.Wait(f) }, deliverClaims(done))
	return nil
}

// IdPPassword is idp_password (vm.IdPHost).
func (g *game) IdPPassword(provider string, conn vm.ConnID, user, pass, caller string, done func(vm.IdPClaims, vm.IdPError) error) error {
	f, err := g.admitIdP(provider, idp.KindLDAP, conn, caller)
	if err != nil {
		return err
	}
	g.runIdP(f, false, func() (any, idp.Code) { return g.cfg.IdP.Password(f, user, pass) }, deliverClaims(done))
	return nil
}

func deliverClaims(done func(vm.IdPClaims, vm.IdPError) error) func(any, idp.Code) error {
	return func(res any, code idp.Code) error {
		c, _ := res.(idp.Claims)
		return done(vm.IdPClaims{Issuer: c.Issuer, Subject: c.Subject, Name: c.Name}, vmCode(code))
	}
}

// startIdP lets efuns start flows. Flow goroutines end with g.ctx, the flow's deadline
// or a cancel; Run waits for them through pool.
func (g *game) startIdP(pool *sync.WaitGroup) {
	if g.cfg.IdP != nil {
		g.idpPool = pool
	}
}

// cancelIdP ends the flows of a connection that went away.
func (g *game) cancelIdP(id vm.ConnID) {
	if g.cfg.IdP != nil {
		g.cfg.IdP.CancelConn(int64(id))
	}
}
