package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSubpathHTML(t *testing.T) {
	fsys := fstest.MapFS{"index.html": {Data: []byte(`<html><head><script src="./assets/app.js"></script><link href="/favicon-32.png"></head></html>`)}}
	spa := NewSPA(fsys).WithBasePath(BasePath("https://central.example/acesso-remoto/"))
	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, httptest.NewRequest("GET", "/devices/42", nil))
	for _, want := range []string{`<base href="/acesso-remoto/">`, `src="/acesso-remoto/assets/app.js"`, `href="/acesso-remoto/favicon-32.png"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestSubpathCookiesAndRedirect(t *testing.T) {
	for _, loc := range []string{"/login", "https://identity.example/auth", "//identity.example/auth", "/acesso-remoto/login"} {
		h := PrefixResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "token", Path: "/", HttpOnly: true, Secure: true})
			http.SetCookie(w, &http.Cookie{Name: "oidc", Value: "", Path: "/api/", MaxAge: -1})
			http.Redirect(w, r, loc, http.StatusFound)
		}), "/acesso-remoto")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		want := loc
		if loc == "/login" {
			want = "/acesso-remoto/login"
		}
		if rec.Header().Get("Location") != want {
			t.Errorf("redirect %q", rec.Header().Get("Location"))
		}
		cookies := rec.Result().Cookies()
		if len(cookies) != 2 || cookies[0].Path != "/acesso-remoto/" || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[1].Path != "/acesso-remoto/api/" || cookies[1].MaxAge != -1 {
			t.Fatalf("cookies: %+v", cookies)
		}
	}
}

func TestSubpathStreaming(t *testing.T) {
	h := PrefixResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: ready\n\n")
		w.(http.Flusher).Flush()
	}), "/acesso-remoto")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/events", nil))
	if !rec.Flushed || rec.Body.String() != "data: ready\n\n" {
		t.Fatal("SSE did not flush")
	}
}

func TestSubpathWebSocketUpgrade(t *testing.T) {
	h := PrefixResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		_ = rw.Flush()
	}), "/acesso-remoto")
	server := httptest.NewServer(h)
	defer server.Close()
	req, err := http.NewRequest("GET", server.URL+"/ws/id", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %d", res.StatusCode)
	}
}
