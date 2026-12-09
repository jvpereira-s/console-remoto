package glpiauth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBridgeUsesTLSLoopbackAndNativeSession(t *testing.T) {
	service, _, _ := setup(t)
	secret, code, state, binding := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	var consumed, loggedOut atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/plugins/centralmarcas/front/ponte-interna.php" || r.URL.RawQuery != "" ||
			!strings.HasPrefix(r.Host, "example.com:") || r.Header.Get("X-Central-Ponte-Secret") != secret ||
			r.Header.Get("Cookie") != "glpi_test=native" || r.Method != http.MethodGet {
			t.Errorf("unexpected request to GLPI: %s %s %s (cookies %d)", r.Method, r.Host, r.URL, len(r.Cookies()))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.Header.Get("X-Central-Ponte-Operacao") {
		case "trocar":
			if r.Header.Get("X-Central-Ponte-Destino") != "console" || r.Header.Get("X-Central-Ponte-Codigo") != code ||
				r.Header.Get("X-Central-Ponte-Estado") != state || consumed.Swap(true) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"id":7,"login":"Amaury","perfil_nome":"Central - Atendimento","vinculo":"` + binding + `"}`))
		case "validar", "sair":
			if loggedOut.Load() || r.Header.Get("X-Central-Ponte-Vinculo") != binding {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("X-Central-Ponte-Operacao") == "sair" {
				loggedOut.Store(true)
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	bridge := NewBridge(service, "https://example.com:"+u.Port(), secret, "glpi_test")
	transport := bridge.client.Transport.(*http.Transport)
	transport.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	t.Cleanup(transport.CloseIdleConnections)

	req := httptest.NewRequest(http.MethodPost, "https://example.com/acesso-remoto/api", nil)
	if _, _, err := bridge.Exchange(req, code, state); !errors.Is(err, ErrBridgeSession) {
		t.Fatalf("cookie-free exchange: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: "glpi_test", Value: "native"})
	req.AddCookie(&http.Cookie{Name: "unrelated", Value: "private"})
	user, gotBinding, err := bridge.Exchange(req, code, state)
	if err != nil || user == nil || user.Username != "Amaury" || gotBinding != binding {
		t.Fatalf("exchange = %v, binding present %v, error %v", user != nil, gotBinding == binding, err)
	}
	if _, _, err := bridge.Exchange(req, code, state); !errors.Is(err, ErrBridgeSession) {
		t.Fatalf("replayed code: %v", err)
	}
	if err := bridge.Validate(req, binding); err != nil {
		t.Fatal(err)
	}
	if err := bridge.Logout(req, binding); err != nil {
		t.Fatal(err)
	}
	if err := bridge.Validate(req, binding); !errors.Is(err, ErrBridgeSession) {
		t.Fatalf("session survived logout: %v", err)
	}
}
