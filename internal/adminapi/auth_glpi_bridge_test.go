package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/bropines/rdpanel/internal/auth"
	"github.com/bropines/rdpanel/internal/glpiauth"
	"github.com/bropines/rdpanel/internal/store"
)

type testGLPIBridge struct {
	user      *store.User
	active    atomic.Bool
	exchanged atomic.Bool
	loggedOut atomic.Bool
}

func (b *testGLPIBridge) Exchange(_ *http.Request, code, state string) (*store.User, string, error) {
	if code != "valid" || len(state) != 64 || !b.active.Load() || b.exchanged.Swap(true) {
		return nil, "", glpiauth.ErrBridgeSession
	}
	return b.user, "native-binding", nil
}

func (b *testGLPIBridge) Validate(_ *http.Request, binding string) error {
	if binding != "native-binding" || !b.active.Load() {
		return glpiauth.ErrBridgeSession
	}
	return nil
}

func (b *testGLPIBridge) Logout(r *http.Request, binding string) error {
	if err := b.Validate(r, binding); err != nil {
		return err
	}
	b.loggedOut.Store(true)
	b.active.Store(false)
	return nil
}

func TestGLPIBridgePreservesAdminMFAAndSingleLogout(t *testing.T) {
	e := newTEnv(t)
	u := e.user("alice", "correct horse", store.RoleAdmin)
	if err := e.st.Settings.Set(context.Background(), store.SettingRequireAdmin2FA, true, nil); err != nil {
		t.Fatal(err)
	}
	bridge := &testGLPIBridge{user: u}
	bridge.active.Store(true)
	e.deps.GLPIBridge = bridge
	r := chi.NewRouter()
	r.Route("/api/v1/admin", func(r chi.Router) { Register(r, e.deps) })
	r.With(SessionMiddleware(e.deps), RequireUser).Get("/api/protected", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	e.srv = httptest.NewTLSServer(r)
	t.Cleanup(e.srv.Close)
	c := e.client()
	c.hc.Transport = e.srv.Client().Transport

	exchange := func(want int) map[string]any {
		t.Helper()
		code, body, _ := c.do(http.MethodPost, "/auth/ponte/trocar", map[string]string{"codigo": "valid"})
		if code != want {
			t.Fatalf("bridge exchange: got %d, want %d (%v)", code, want, body)
		}
		return body
	}
	start := func() {
		t.Helper()
		code, _, response := c.do(http.MethodPost, "/auth/ponte/iniciar", nil)
		if code != http.StatusOK {
			t.Fatalf("bridge start: %d", code)
		}
		for _, cookie := range response.Cookies() {
			if cookie.Name == bridgeStateCookie && cookie.Secure && cookie.HttpOnly && cookie.SameSite == http.SameSiteStrictMode {
				return
			}
		}
		t.Fatal("missing secure state cookie")
	}
	exchange(http.StatusUnauthorized)
	start()
	me, _ := exchange(http.StatusOK)["me"].(map[string]any)
	if me["must_enroll_totp"] != true {
		t.Fatalf("bridge bypassed admin enrollment: %v", me)
	}
	secret, _ := enrollTOTP(t, e, c)
	code, body, _ := c.do(http.MethodPost, "/auth/logout", nil)
	if code != http.StatusOK || body["saida"] != "/front/logout.php" || !bridge.loggedOut.Load() || bridge.active.Load() {
		t.Fatalf("console did not end native session: %d %v", code, body)
	}

	bridge.active.Store(true)
	start()
	exchange(http.StatusUnauthorized)
	bridge.exchanged.Store(false)
	start()
	if exchange(http.StatusOK)["mfa_required"] != true {
		t.Fatal("bridge bypassed enrolled TOTP")
	}
	pending := c.cookie(SessionCookie)
	if code, _, _ := c.do(http.MethodGet, "/api/protected", nil); code != http.StatusUnauthorized {
		t.Fatalf("pending MFA authorized: %d", code)
	}
	e.clk.advance(30 * time.Second)
	otp, err := auth.TOTPCode(secret, e.clk.now())
	if err != nil {
		t.Fatal(err)
	}
	code, body, _ = c.do(http.MethodPost, "/auth/mfa", map[string]string{"code": otp})
	if code != http.StatusOK || c.cookie(SessionCookie) == pending {
		t.Fatalf("MFA did not rotate session: %d %v", code, body)
	}
	if code, _, _ := c.do(http.MethodGet, "/api/protected", nil); code != http.StatusTeapot {
		t.Fatalf("MFA session rejected: %d", code)
	}
	bridge.active.Store(false)
	if code, _, _ := c.do(http.MethodGet, "/api/protected", nil); code != http.StatusUnauthorized {
		t.Fatalf("MFA rotation lost the native binding: %d", code)
	}
}
