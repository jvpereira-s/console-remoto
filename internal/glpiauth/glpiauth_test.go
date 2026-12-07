package glpiauth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bropines/rdpanel/internal/db/dbtest"
	"github.com/bropines/rdpanel/internal/store"
)

// fakeGLPI answers initSession/getFullSession/killSession like GLPI 11.
type fakeGLPI struct {
	mu     sync.Mutex
	users  map[string]fakeUser // login -> user
	killed int
	status int // forced initSession status (0: normal)
}

type fakeUser struct {
	id        string // JSON literal: 7 or "7"
	login     string
	password  string
	friendly  string
	iface     string
	profile   string
	sessToken string
}

func (f *fakeGLPI) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apirest.php/initSession":
			if f.status != 0 {
				w.WriteHeader(f.status)
				return
			}
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Authorization"), "Basic "))
			login, pass, _ := strings.Cut(string(raw), ":")
			for _, u := range f.users {
				// GLPI logins are case-insensitive (MySQL collation).
				if strings.EqualFold(u.login, login) && u.password == pass {
					_, _ = w.Write([]byte(`{"session_token":"` + u.sessToken + `"}`))
					return
				}
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`["ERROR_GLPI_LOGIN","Identificador ou senha incorretos"]`))
		case "/apirest.php/getFullSession":
			for _, u := range f.users {
				if r.Header.Get("Session-Token") == u.sessToken {
					_, _ = w.Write([]byte(`{"session":{"glpiID":` + u.id + `,"glpiname":"` + u.login +
						`","glpifriendlyname":"` + u.friendly + `","glpiactiveprofile":{"name":"` + u.profile +
						`","interface":"` + u.iface + `"}}}`))
					return
				}
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/apirest.php/killSession":
			f.killed++
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func setup(t *testing.T) (*Service, *store.Store, *fakeGLPI) {
	t.Helper()
	f := &fakeGLPI{users: map[string]fakeUser{
		"amaury": {id: "7", login: "Amaury", password: "senha-do-glpi", friendly: "Amaury Souza",
			iface: "central", profile: "Central - Atendimento", sessToken: "s-amaury"},
		"jair": {id: `"8"`, login: "jair", password: "outra-senha", friendly: "",
			iface: "central", profile: "Technician", sessToken: "s-jair"},
		"site": {id: "9", login: "chamados-site", password: "x", friendly: "Site",
			iface: "helpdesk", profile: "Self-Service", sessToken: "s-site"},
		"admin": {id: "2", login: "admin", password: "glpi-admin", friendly: "Admin",
			iface: "central", profile: "Super-Admin", sessToken: "s-admin"},
	}}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	st := store.New(dbtest.Open(t))
	svc := New(Options{Store: st, URL: srv.URL + "/", UserGroup: "Técnicos"})
	return svc, st, f
}

func TestNewOffWithoutURL(t *testing.T) {
	if New(Options{URL: "  "}) != nil {
		t.Fatal("empty URL must turn GLPI login off")
	}
}

func TestFirstLoginCreatesUserAndLaterLoginsReuseIt(t *testing.T) {
	ctx := context.Background()
	svc, st, f := setup(t)
	g := &store.UserGroup{Name: "Técnicos"}
	if err := st.UserGroups.Create(ctx, g); err != nil {
		t.Fatal(err)
	}

	u, err := svc.Authenticate(ctx, "amaury", "senha-do-glpi")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if u.Username != "Amaury" || u.DisplayName != "Amaury Souza" || u.Role != store.RoleUser ||
		!u.IsLDAP || u.LDAPDN != "glpi:7" || u.HasPassword() || u.UserGroupID == nil || *u.UserGroupID != g.ID {
		t.Fatalf("provisioned user = %+v", u)
	}
	if f.killed != 1 {
		t.Errorf("GLPI session must be closed after the check (killed=%d)", f.killed)
	}

	// The name changed in GLPI: the next login refreshes it, same panel user.
	f.users["amaury"] = func(x fakeUser) fakeUser { x.friendly = "Amaury S."; return x }(f.users["amaury"])
	u2, err := svc.Authenticate(ctx, "AMAURY", "senha-do-glpi")
	if err != nil || u2.ID != u.ID || u2.DisplayName != "Amaury S." {
		t.Fatalf("second login = %+v, %v", u2, err)
	}

	// glpiID as a string, no friendly name, no group configured.
	u3, err := svc.Authenticate(ctx, "jair", "outra-senha")
	if err != nil || u3.LDAPDN != "glpi:8" || u3.DisplayName != "jair" {
		t.Fatalf("jair = %+v, %v", u3, err)
	}
}

func TestRefusals(t *testing.T) {
	ctx := context.Background()
	svc, st, f := setup(t)

	if _, err := svc.Authenticate(ctx, "amaury", "errada"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "a:b", "x"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("colon in user name: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "chamados-site", "x"); !errors.Is(err, ErrNotTechnician) {
		t.Errorf("self-service profile: %v", err)
	}
	// The panel's own admin is never taken over by the GLPI user of the same name.
	if err := st.Users.Create(ctx, &store.User{Username: "admin", Role: store.RoleAdmin, Status: store.UserActive,
		PasswordHash: "x", PasswordAlgo: "argon2id"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, "admin", "glpi-admin"); !errors.Is(err, ErrLocalAccount) {
		t.Errorf("local account: %v", err)
	}
	f.status = http.StatusInternalServerError
	if _, err := svc.Authenticate(ctx, "amaury", "senha-do-glpi"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("GLPI down: %v", err)
	}
	f.status = 0
	// Only the listed profiles: "Technician" (jair) is refused, the other passes.
	svc.profiles = []string{"Central - Atendimento"}
	if _, err := svc.Authenticate(ctx, "jair", "outra-senha"); !errors.Is(err, ErrNotTechnician) {
		t.Errorf("profile not listed: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "amaury", "senha-do-glpi"); err != nil {
		t.Errorf("listed profile: %v", err)
	}
	if n, _ := st.Users.Count(ctx); n != 2 {
		t.Errorf("refused logins must not create users (count=%d)", n)
	}
}

type fakeLDAP struct{ calls int }

func (l *fakeLDAP) Authenticate(context.Context, string, string) (*store.User, error) {
	l.calls++
	return nil, errors.New("ldap: disabled")
}

func TestChain(t *testing.T) {
	ctx := context.Background()
	svc, st, _ := setup(t)
	l := &fakeLDAP{}
	c := Chain{Store: st, GLPI: svc, LDAP: l}

	if _, err := c.Authenticate(ctx, "Amaury", "senha-do-glpi"); err != nil {
		t.Fatalf("chain login: %v", err)
	}
	if l.calls != 0 {
		t.Errorf("LDAP must not be asked after GLPI accepted")
	}
	// A GLPI-linked user with a wrong password is not handed to LDAP.
	if _, err := c.Authenticate(ctx, "Amaury", "errada"); err == nil || l.calls != 0 {
		t.Errorf("GLPI user, wrong password: err=%v ldap calls=%d", err, l.calls)
	}
	// Unknown to GLPI: LDAP gets its turn.
	if _, err := c.Authenticate(ctx, "ninguem", "x"); err == nil || l.calls != 1 {
		t.Errorf("unknown user: err=%v ldap calls=%d", err, l.calls)
	}
	// GLPI off: plain LDAP, as before.
	if _, err := (Chain{Store: st, LDAP: l}).Authenticate(ctx, "ninguem", "x"); err == nil || l.calls != 2 {
		t.Errorf("GLPI off: err=%v ldap calls=%d", err, l.calls)
	}
}
