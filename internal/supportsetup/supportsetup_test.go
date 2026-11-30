package supportsetup

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bropines/rdpanel/internal/auth"
	"github.com/bropines/rdpanel/internal/db/dbtest"
	"github.com/bropines/rdpanel/internal/store"
)

type live struct {
	st      *store.Store
	roleID  int64
	dg      map[string]int64
	admin   *store.User
	rules   []*store.ConnectionACL
	otherUG int64
}

func ptr(v int64) *int64 { return &v }

// seedLive mirrors the production database: one admin, three device groups,
// the "suporte" role, three rules and no devices.
func seedLive(t *testing.T) *live {
	t.Helper()
	ctx := context.Background()
	l := &live{st: store.New(dbtest.Open(t)), dg: map[string]int64{}}
	st := l.st
	l.admin = &store.User{Username: "admin", Role: store.RoleAdmin}
	must(t, st.Users.Create(ctx, l.admin))
	for _, n := range []string{"Cibox", "MEDAL", "Cross"} {
		g := &store.DeviceGroup{Name: n}
		must(t, st.DeviceGroups.Create(ctx, g))
		l.dg[n] = g.ID
	}
	role := &store.ControlRole{Name: "Suporte", AllowKeyboardMouse: true, AllowClipboard: true}
	must(t, st.ControlRoles.Create(ctx, role))
	l.roleID = role.ID
	other := &store.UserGroup{Name: "Outros", Visibility: store.VisibilitySelf}
	must(t, st.UserGroups.Create(ctx, other))
	l.otherUG = other.ID
	l.rules = []*store.ConnectionACL{
		{Name: "Admin total", UserID: &l.admin.ID, ControlRoleID: ptr(role.ID), Action: store.ACLActionAllow, Priority: 10, Enabled: true},
		{Name: "Bloqueia Cross", DeviceGroupID: ptr(l.dg["Cross"]), Action: store.ACLActionDeny, Priority: 150, Enabled: true},
		{Name: "Outros nega", UserGroupID: ptr(other.ID), Action: store.ACLActionDeny, Priority: 900, Enabled: true},
	}
	for _, a := range l.rules {
		must(t, st.ConnectionACLs.Create(ctx, a))
	}
	return l
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func privateDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "creds")
	must(t, os.Mkdir(d, 0o700))
	return d
}

func TestDryRunWritesNothing(t *testing.T) {
	l := seedLive(t)
	ctx := context.Background()
	p, err := BuildPlan(ctx, l.st, DefaultSpec())
	must(t, err)
	if !p.OK() {
		t.Fatalf("errors: %v", p.Errors)
	}
	if !p.CreateGroup || len(p.CreateUsers) != 4 || len(p.CreateRules) != 3 || p.RetiredID != 0 {
		t.Fatalf("plan: %+v", p)
	}
	if p.Priority != 151 {
		t.Fatalf("priority = %d, want 151 (after deny 150, ignoring other-group deny 900)", p.Priority)
	}
	if _, err := l.st.UserGroups.GetByName(ctx, "Suporte Central"); err == nil {
		t.Fatal("dry run created the group")
	}
	if !strings.Contains(strings.Join(p.Lines(), "\n"), "david") {
		t.Fatalf("plan does not mention the retired user: %v", p.Lines())
	}
}

func TestApplyCreatesAndIsIdempotent(t *testing.T) {
	l := seedLive(t)
	ctx := context.Background()
	spec := DefaultSpec()
	p, err := BuildPlan(ctx, l.st, spec)
	must(t, err)
	path := filepath.Join(privateDir(t), "tecnicos.txt")
	pw, created, err := PrepareCredentials(path, p.NewUsernames(), time.Now())
	must(t, err)
	if !created || len(pw) != 4 {
		t.Fatalf("created=%v pw=%d", created, len(pw))
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", fi.Mode().Perm())
		}
	}
	res, err := Apply(ctx, l.st, spec, pw)
	must(t, err)
	out := strings.Join(res.Lines, "\n") + strings.Join(res.Plan.Lines(), "\n")
	for _, v := range pw {
		if strings.Contains(out, v) {
			t.Fatal("password leaked into output")
		}
	}

	g, err := l.st.UserGroups.GetByName(ctx, "Suporte Central")
	must(t, err)
	if g.Visibility != store.VisibilitySelf || g.CanShareLinks {
		t.Fatalf("group %+v", g)
	}
	h := auth.NewHasher()
	for _, tech := range spec.Technicians {
		u, err := l.st.Users.GetByUsername(ctx, tech.Username)
		must(t, err)
		if u.Role != store.RoleUser || u.Status != store.UserActive || u.UserGroupID == nil || *u.UserGroupID != g.ID {
			t.Fatalf("user %+v", u)
		}
		if !h.Verify(u.PasswordHash, pw[tech.Username]) {
			t.Fatalf("%s: password from file does not verify", tech.Username)
		}
	}
	acls, err := l.st.ConnectionACLs.List(ctx)
	must(t, err)
	if len(acls) != 6 {
		t.Fatalf("rules = %d, want 6", len(acls))
	}
	byName := map[string]*store.ConnectionACL{}
	for _, a := range acls {
		byName[a.Name] = a
	}
	for _, old := range l.rules {
		a := byName[old.Name]
		if a == nil || a.Priority != old.Priority || a.Action != old.Action || !a.Enabled {
			t.Fatalf("existing rule changed: %+v", a)
		}
	}
	for _, dg := range spec.DeviceGroups {
		a := byName[spec.RuleName(dg)]
		if a == nil || a.Action != store.ACLActionAllow || a.Priority != 151 || !a.Enabled ||
			a.UserGroupID == nil || *a.UserGroupID != g.ID || a.DeviceGroupID == nil || *a.DeviceGroupID != l.dg[dg] ||
			a.ControlRoleID == nil || *a.ControlRoleID != l.roleID || a.UserID != nil || a.DeviceID != nil {
			t.Fatalf("rule for %s: %+v", dg, a)
		}
	}

	// Second run: nothing to do, no passwords needed, hashes untouched.
	before, _ := l.st.Users.GetByUsername(ctx, "amaury")
	p2, err := BuildPlan(ctx, l.st, spec)
	must(t, err)
	if !p2.OK() || p2.Changes() {
		t.Fatalf("second plan: ok=%v changes=%v %v", p2.OK(), p2.Changes(), p2.Lines())
	}
	_, err = Apply(ctx, l.st, spec, nil)
	must(t, err)
	after, _ := l.st.Users.GetByUsername(ctx, "amaury")
	if before.PasswordHash != after.PasswordHash {
		t.Fatal("hash changed on re-run")
	}
	acls, _ = l.st.ConnectionACLs.List(ctx)
	if len(acls) != 6 {
		t.Fatalf("re-run added rules: %d", len(acls))
	}
}

func TestExistingTechnicianKeepsHash(t *testing.T) {
	l := seedLive(t)
	ctx := context.Background()
	g := &store.UserGroup{Name: "Suporte Central", Visibility: store.VisibilitySelf}
	must(t, l.st.UserGroups.Create(ctx, g))
	u := &store.User{Username: "lucas", PasswordHash: "keep-me", PasswordAlgo: "argon2id", UserGroupID: &g.ID}
	must(t, l.st.Users.Create(ctx, u))

	p, err := BuildPlan(ctx, l.st, DefaultSpec())
	must(t, err)
	if !p.OK() || p.CreateGroup || len(p.CreateUsers) != 3 {
		t.Fatalf("plan %v", p.Lines())
	}
	pw, _, err := PrepareCredentials(filepath.Join(privateDir(t), "c.txt"), p.NewUsernames(), time.Now())
	must(t, err)
	if _, ok := pw["lucas"]; ok {
		t.Fatal("existing user got a new password")
	}
	_, err = Apply(ctx, l.st, DefaultSpec(), pw)
	must(t, err)
	got, _ := l.st.Users.GetByUsername(ctx, "lucas")
	if got.PasswordHash != "keep-me" {
		t.Fatal("existing hash overwritten")
	}
}

func TestRefusesDivergentState(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(t *testing.T, l *live){
		"admin technician": func(t *testing.T, l *live) {
			must(t, l.st.Users.Create(ctx, &store.User{Username: "amaury", Role: store.RoleAdmin}))
		},
		"disabled technician": func(t *testing.T, l *live) {
			g := &store.UserGroup{Name: "Suporte Central", Visibility: store.VisibilitySelf}
			must(t, l.st.UserGroups.Create(ctx, g))
			must(t, l.st.Users.Create(ctx, &store.User{Username: "jair", Status: store.UserDisabled, UserGroupID: &g.ID}))
		},
		"technician in other group": func(t *testing.T, l *live) {
			must(t, l.st.Users.Create(ctx, &store.User{Username: "matheus", UserGroupID: &l.otherUG}))
		},
		"group shared": func(t *testing.T, l *live) {
			must(t, l.st.UserGroups.Create(ctx, &store.UserGroup{Name: "Suporte Central", Visibility: store.VisibilityShared}))
		},
		"group with share links": func(t *testing.T, l *live) {
			must(t, l.st.UserGroups.Create(ctx, &store.UserGroup{Name: "Suporte Central", Visibility: store.VisibilitySelf, CanShareLinks: true}))
		},
		"device group missing": func(t *testing.T, l *live) {
			g, _ := l.st.DeviceGroups.GetByName(ctx, "MEDAL")
			g.Name = "MEDAL antigo"
			must(t, l.st.DeviceGroups.Update(ctx, g))
		},
		"rule with other role": func(t *testing.T, l *live) {
			g := &store.UserGroup{Name: "Suporte Central", Visibility: store.VisibilitySelf}
			must(t, l.st.UserGroups.Create(ctx, g))
			r := &store.ControlRole{Name: "Somente ver"}
			must(t, l.st.ControlRoles.Create(ctx, r))
			must(t, l.st.ConnectionACLs.Create(ctx, &store.ConnectionACL{Name: "x", UserGroupID: &g.ID,
				DeviceGroupID: ptr(l.dg["Cibox"]), ControlRoleID: &r.ID, Action: store.ACLActionAllow, Priority: 5, Enabled: true}))
		},
		"rule name taken": func(t *testing.T, l *live) {
			must(t, l.st.ConnectionACLs.Create(ctx, &store.ConnectionACL{Name: "Suporte Central → Cross",
				Action: store.ACLActionDeny, Priority: 5, Enabled: true}))
		},
		"retired is admin": func(t *testing.T, l *live) {
			must(t, l.st.Users.Create(ctx, &store.User{Username: "david", Role: store.RoleAdmin}))
		},
		"retired not exact": func(t *testing.T, l *live) {
			must(t, l.st.Users.Create(ctx, &store.User{Username: "David"}))
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			l := seedLive(t)
			setup(t, l)
			usersBefore := countUsers(t, l.st)
			p, err := BuildPlan(ctx, l.st, DefaultSpec())
			must(t, err)
			if p.OK() {
				t.Fatalf("plan accepted: %v", p.Lines())
			}
			pw := map[string]string{"amaury": "a", "lucas": "b", "jair": "c", "matheus": "d"}
			if _, err := Apply(ctx, l.st, DefaultSpec(), pw); err == nil {
				t.Fatal("apply accepted")
			}
			if n := countUsers(t, l.st); n != usersBefore {
				t.Fatalf("users %d -> %d", usersBefore, n)
			}
		})
	}
}

func TestRoleMissing(t *testing.T) {
	l := seedLive(t)
	spec := DefaultSpec()
	spec.RoleName = "inexistente"
	p, err := BuildPlan(context.Background(), l.st, spec)
	must(t, err)
	if p.OK() {
		t.Fatal("missing role accepted")
	}
}

func countUsers(t *testing.T, st *store.Store) int {
	t.Helper()
	_, n, err := st.Users.List(context.Background(), store.ListUsersParams{})
	must(t, err)
	return n
}

func TestApplyWithoutPasswordsWritesNothing(t *testing.T) {
	l := seedLive(t)
	ctx := context.Background()
	if _, err := Apply(ctx, l.st, DefaultSpec(), map[string]string{"amaury": "x"}); err == nil {
		t.Fatal("apply without all passwords accepted")
	}
	if _, err := l.st.UserGroups.GetByName(ctx, "Suporte Central"); err == nil {
		t.Fatal("group created")
	}
}

func TestRetiredUserDisabledAndTokensRevoked(t *testing.T) {
	l := seedLive(t)
	ctx := context.Background()
	d := &store.User{Username: "david"}
	must(t, l.st.Users.Create(ctx, d))
	other := &store.User{Username: "outro"}
	must(t, l.st.Users.Create(ctx, other))
	for _, uid := range []int64{d.ID, d.ID, other.ID} {
		sum := make([]byte, 32)
		_, _ = rand.Read(sum)
		must(t, l.st.AuthTokens.Create(ctx, &store.AuthToken{UserID: uid, Kind: store.TokenWeb,
			TokenSHA256: sum, ExpiresAt: time.Now().Add(time.Hour)}))
	}
	p, err := BuildPlan(ctx, l.st, DefaultSpec())
	must(t, err)
	pw, _, err := PrepareCredentials(filepath.Join(privateDir(t), "c.txt"), p.NewUsernames(), time.Now())
	must(t, err)
	res, err := Apply(ctx, l.st, DefaultSpec(), pw)
	must(t, err)
	if res.Revoked != 2 {
		t.Fatalf("revoked %d, want 2", res.Revoked)
	}
	got, _ := l.st.Users.GetByUsername(ctx, "david")
	if got.Status != store.UserDisabled || got.Role != store.RoleUser {
		t.Fatalf("david %+v", got)
	}
	o, _ := l.st.Users.GetByUsername(ctx, "outro")
	if o.Status != store.UserActive {
		t.Fatal("other user touched")
	}
	if n, _ := l.st.AuthTokens.RevokeForUser(ctx, other.ID, "", "probe"); n != 1 {
		t.Fatalf("other user's token was revoked (left %d)", n)
	}
	// Re-run: already disabled, no tokens left.
	res, err = Apply(ctx, l.st, DefaultSpec(), nil)
	must(t, err)
	if res.Revoked != 0 {
		t.Fatalf("re-run revoked %d", res.Revoked)
	}
}

func TestCredentialsFile(t *testing.T) {
	users := []string{"amaury", "lucas"}
	t.Run("reuse existing file without touching it", func(t *testing.T) {
		path := filepath.Join(privateDir(t), "c.txt")
		first, created, err := PrepareCredentials(path, users, time.Now())
		must(t, err)
		if !created {
			t.Fatal("not created")
		}
		raw, _ := os.ReadFile(path)
		again, created, err := PrepareCredentials(path, []string{"lucas"}, time.Now())
		must(t, err)
		if created || again["lucas"] != first["lucas"] || len(again) != 1 {
			t.Fatalf("reuse: created=%v %v", created, again)
		}
		raw2, _ := os.ReadFile(path)
		if string(raw) != string(raw2) {
			t.Fatal("file modified")
		}
	})
	t.Run("existing file missing a user fails and is kept", func(t *testing.T) {
		path := filepath.Join(privateDir(t), "c.txt")
		_, _, err := PrepareCredentials(path, users, time.Now())
		must(t, err)
		raw, _ := os.ReadFile(path)
		if _, _, err := PrepareCredentials(path, []string{"jair"}, time.Now()); err == nil {
			t.Fatal("accepted")
		}
		raw2, _ := os.ReadFile(path)
		if string(raw) != string(raw2) {
			t.Fatal("file modified")
		}
	})
	t.Run("missing parent is created private", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "novo", "c.txt")
		_, _, err := PrepareCredentials(path, users, time.Now())
		must(t, err)
		if runtime.GOOS != "windows" {
			fi, _ := os.Stat(filepath.Dir(path))
			if fi.Mode().Perm() != 0o700 {
				t.Fatalf("dir mode %v", fi.Mode().Perm())
			}
		}
	})
	if runtime.GOOS == "windows" {
		return
	}
	t.Run("open parent refused", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "aberto")
		must(t, os.Mkdir(dir, 0o700))
		must(t, os.Chmod(dir, 0o755))
		if _, _, err := PrepareCredentials(filepath.Join(dir, "c.txt"), users, time.Now()); err == nil {
			t.Fatal("accepted 0755 parent")
		}
		if _, err := os.Stat(filepath.Join(dir, "c.txt")); err == nil {
			t.Fatal("file written")
		}
	})
	t.Run("readable existing file refused", func(t *testing.T) {
		path := filepath.Join(privateDir(t), "c.txt")
		must(t, os.WriteFile(path, []byte("amaury\tx\nlucas\ty\n"), 0o600))
		must(t, os.Chmod(path, 0o644))
		if _, _, err := PrepareCredentials(path, users, time.Now()); err == nil {
			t.Fatal("accepted 0644 file")
		}
	})
	t.Run("symlink refused", func(t *testing.T) {
		dir := privateDir(t)
		target := filepath.Join(dir, "alvo")
		must(t, os.WriteFile(target, []byte("amaury\tx\nlucas\ty\n"), 0o600))
		link := filepath.Join(dir, "c.txt")
		must(t, os.Symlink(target, link))
		if _, _, err := PrepareCredentials(link, users, time.Now()); err == nil {
			t.Fatal("accepted symlink")
		}
	})
}
