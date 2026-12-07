package adminapi

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bropines/rdpanel/internal/store"
)

// fakeGLPILogin is a GLPI REST API with one technician (tecnico / senha-glpi)
// and one Self-Service account (cliente / senha-cliente).
func fakeGLPILogin(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apirest.php/initSession":
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Authorization"), "Basic "))
			switch string(raw) {
			case "tecnico:senha-glpi":
				_, _ = w.Write([]byte(`{"session_token":"t"}`))
			case "cliente:senha-cliente":
				_, _ = w.Write([]byte(`{"session_token":"c"}`))
			default:
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`["ERROR_GLPI_LOGIN",""]`))
			}
		case "/apirest.php/getFullSession":
			if r.Header.Get("Session-Token") == "t" {
				_, _ = w.Write([]byte(`{"session":{"glpiID":41,"glpiname":"tecnico","glpifriendlyname":"Técnico da Central","glpiactiveprofile":{"name":"Central - Atendimento","interface":"central"}}}`))
			} else {
				_, _ = w.Write([]byte(`{"session":{"glpiID":42,"glpiname":"cliente","glpiactiveprofile":{"name":"Self-Service","interface":"helpdesk"}}}`))
			}
		case "/apirest.php/killSession":
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// One login per technician, with the GLPI user name and password: the panel
// creates a non-admin user on the first login and stores no password.
func TestGLPILoginPanel(t *testing.T) {
	e := newB2Env(t, b2opts{glpiURL: fakeGLPILogin(t)})
	root := e.user("admin", testPassword, store.RoleAdmin)

	for range 2 {
		code, m := e.client().login("tecnico", "senha-glpi")
		if code != http.StatusOK {
			t.Fatalf("GLPI login: %d %v", code, m)
		}
		me, _ := m["me"].(map[string]any)
		usr, _ := me["user"].(map[string]any)
		if usr["username"] != "tecnico" || usr["role"] != "user" || usr["has_password"] != false {
			t.Fatalf("me = %v", me)
		}
	}
	u, err := e.st.Users.GetByUsername(e.ctx, "tecnico")
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != store.RoleUser || !u.IsLDAP || u.LDAPDN != "glpi:41" || u.HasPassword() || u.DisplayName != "Técnico da Central" {
		t.Fatalf("GLPI user = %+v", u)
	}
	if code, _ := e.client().login("tecnico", "errada"); code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", code)
	}
	if code, _ := e.client().login("cliente", "senha-cliente"); code != http.StatusUnauthorized {
		t.Fatalf("Self-Service account must not sign in: %d", code)
	}
	if _, err := e.st.Users.GetByUsername(e.ctx, "cliente"); err == nil {
		t.Fatal("Self-Service account was provisioned")
	}
	// The shared local admin keeps its own password and is never linked to GLPI.
	if code, m := e.client().login("admin", testPassword); code != http.StatusOK {
		t.Fatalf("local admin: %d %v", code, m)
	}
	got, _ := e.st.Users.GetByID(e.ctx, root.ID)
	if got.IsLDAP || got.Role != store.RoleAdmin {
		t.Fatalf("local admin changed: %+v", got)
	}
}
