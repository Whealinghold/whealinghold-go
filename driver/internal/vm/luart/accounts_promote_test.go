package luart

import (
	"strings"
	"testing"
)

// Tests for /promote: the site owner sets any character to any role. They use the world of
// accounts_lib_test.go and the shipped roles: the first account is the site owner.

// promoteWorld has site owner "root" (conn 1), and players "wizz" (conn 2) and "vic" (conn 3).
func promoteWorld(t *testing.T) *world { return promoteWorldCfg(t, "") }

func promoteWorldCfg(t *testing.T, cfg string) *world {
	t.Helper()
	w := newWorld(t, cfg, nil)
	w.register(1, "root", "root")
	w.register(2, "wizz", "wizz")
	w.register(3, "vic", "vic")
	w.take(1)
	w.take(2)
	w.take(3)
	return w
}

func lastAudit(w *world, kind string) (string, bool) {
	for k, v := range w.docs {
		if strings.HasPrefix(k, "audit/") && strings.Contains(v, `"kind":"`+kind+`"`) {
			return v, true
		}
	}
	return "", false
}

func TestFirstAccountSiteOwnerThenPlayers(t *testing.T) {
	w := promoteWorld(t)
	for login, want := range map[string]string{"root": "site_owner", "wizz": "player", "vic": "player"} {
		if got := w.role(login, login); got != want {
			t.Errorf("%s: role %q, want %q", login, got, want)
		}
	}
}

func TestPromoteSetsAnyLevel(t *testing.T) {
	w := promoteWorldCfg(t, "reset_limit = 50,") // /promote shares the /reset limit
	// Every level, up and down, including site owner. The role name may be spelt several ways.
	for _, tc := range []struct{ typed, want string }{
		{"moderator", "moderator"}, {"wizard", "wizard"}, {"arch wizard", "arch_wizard"},
		{"Arch-Wizard", "arch_wizard"}, {"admin", "admin"}, {"site owner", "site_owner"},
		{"site_owner", "site_owner"}, {"player", "player"},
	} {
		w.line(1, "/promote vic "+tc.typed)
		got := w.role("vic", "vic")
		if got != tc.want {
			t.Errorf("/promote vic %q: role %q, want %q (said %q)", tc.typed, got, tc.want, w.take(1))
		}
		w.take(1)
		w.take(3)
		w.enter(3, "vic", "vic") // a fresh session for the next round (the old one was kicked)
		w.take(3)
	}
	if v, ok := lastAudit(w, "role"); !ok || !strings.Contains(v, `"by":"root"`) || !strings.Contains(v, `"character":"vic"`) {
		t.Errorf("no audit entry for a role change: %q", v)
	}
}

func TestPromoteMessagesAndKick(t *testing.T) {
	w := promoteWorld(t)
	w.line(1, "/promote vic arch wizard")
	w.expect(1, "vic is now arch wizard (was player)")
	w.expect(3, "Your role changed to arch wizard")
	if w.open[3] {
		t.Error("the promoted character kept its old session")
	}
	w.line(1, "/promote vic arch wizard")
	w.expect(1, "vic is already arch wizard")
	// The change applies at the next login.
	w.enter(3, "vic", "vic")
	w.line(3, "/reset wizz")
	w.expect(3, "You may not do that") // arch wizard has no account.reset
}

func TestPromoteRefusals(t *testing.T) {
	w := promoteWorld(t)
	before := w.docs["account/"+accountID(w, "vic")]

	// Only role.set may do it (admin and site owner): not an arch wizard, not a player.
	w.line(1, "/promote wizz arch wizard")
	w.take(1)
	w.take(2)
	w.enter(2, "wizz", "wizz")
	w.line(2, "/promote vic admin")
	w.expect(2, "You may not do that")
	w.line(3, "/promote vic site_owner")
	w.expect(3, "You may not do that")
	if w.role("vic", "vic") != "player" {
		t.Error("a refused /promote changed a role")
	}

	// The site owner cannot change their own role, and bad input changes nothing.
	for line, want := range map[string]string{
		"/promote root player":      "cannot change your own role",
		"/promote vic emperor":      "Unknown role. Roles: player, moderator, wizard, arch wizard, admin, site owner.",
		"/promote vic":              "Usage",
		"/promote":                  "Usage",
		"/promote nobody admin":     "No such account or character",
		"/promote ../account admin": "No such account or character",
		"/promote vic {red}":        "Unknown role",
	} {
		w.take(1)
		w.line(1, line)
		w.expect(1, want)
	}
	// A login name is not a character name: only characters are promoted.
	w.line(1, "/promote vic{ admin")
	if after := w.docs["account/"+accountID(w, "vic")]; after != before {
		t.Error("a refused /promote changed the account")
	}
	if w.role("root", "root") != "site_owner" {
		t.Error("the site owner lost the role")
	}
}

// A promoted admin can change roles, and still lock a character that ranks below them.
func TestPromotedAdminCanPromote(t *testing.T) {
	w := promoteWorld(t)
	w.line(1, "/promote wizz admin")
	w.take(2)
	w.enter(2, "wizz", "wizz")
	w.line(2, "/promote vic wizard")
	w.expect(2, "vic is now wizard (was player)")
	w.line(2, "/lock vic")
	w.expect(2, "Locked account")
	w.line(2, "/promote wizz player")
	w.expect(2, "cannot change your own role")
}

// /promote shares the admin rate limit, so a hijacked session cannot rewrite every role at once.
func TestPromoteIsRateLimited(t *testing.T) {
	w := promoteWorldCfg(t, "reset_limit = 2,")
	for range 3 {
		w.take(1)
		w.line(1, "/promote vic moderator")
	}
	w.expect(1, "too many times recently")
}

// Choosing a character after logging in does not ask for the password again, even for the
// site owner (elevated_roles is empty by default).
func TestNoSecondPasswordByDefault(t *testing.T) {
	w := promoteWorld(t)
	w.drop(1)
	w.connect(1)
	w.line(1, "root")
	w.pass(1, pw)
	w.line(1, "root")
	if w.secrets[1] != nil {
		t.Fatal("the site owner was asked for the password a second time")
	}
	w.expect(1, "you are root")
}

// /help is the help system, with or without the slash, and not only the bug lines.
func TestSlashHelpIsTheHelpSystem(t *testing.T) {
	w := promoteWorld(t)
	for _, line := range []string{"/help", "help"} {
		w.take(2)
		w.line(2, line)
		if got := w.take(2); !strings.Contains(got, "Start here") || !strings.Contains(got, "Help topics:") {
			t.Errorf("%s: %q", line, got)
		}
	}
	w.take(2)
	w.line(2, "/help bugs")
	w.expect(2, "/bug <text>")
	w.take(2)
	w.line(2, "/bugs help")
	w.expect(2, "Report a problem with /bug")
	// A player does not see staff topics, a site owner does.
	w.take(2)
	w.line(2, "/help staff")
	w.expect(2, "There is no help on")
	w.line(1, "/help staff")
	w.expect(1, "/promote <character> <role>")
}
