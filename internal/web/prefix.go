package web

import (
	"bufio"
	"net"
	"net/http"
	"strings"
)

// PrefixResponses scopes cookies and local redirects without changing internal API routes.
// Apache strips the prefix before forwarding the request. WebSockets and SSE remain streaming.
func PrefixResponses(next http.Handler, prefix string) http.Handler {
	if prefix == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&prefixWriter{ResponseWriter: w, prefix: prefix}, r)
	})
}

type prefixWriter struct {
	http.ResponseWriter
	prefix string
	wrote  bool
}

func (w *prefixWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *prefixWriter) prepare() {
	if w.wrote {
		return
	}
	w.wrote = true
	h := w.Header()
	if loc := h.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
		if loc != w.prefix && !strings.HasPrefix(loc, w.prefix+"/") {
			h.Set("Location", w.prefix+loc)
		}
	}
	cookies := h.Values("Set-Cookie")
	h.Del("Set-Cookie")
	for _, raw := range cookies {
		c, err := http.ParseSetCookie(raw)
		if err == nil && strings.HasPrefix(c.Path, "/") {
			c.Path = w.prefix + c.Path
			raw = c.String()
		}
		h.Add("Set-Cookie", raw)
	}
}
func (w *prefixWriter) WriteHeader(status int)      { w.prepare(); w.ResponseWriter.WriteHeader(status) }
func (w *prefixWriter) Write(b []byte) (int, error) { w.prepare(); return w.ResponseWriter.Write(b) }
func (w *prefixWriter) Flush()                      { w.prepare(); _ = http.NewResponseController(w.ResponseWriter).Flush() }
func (w *prefixWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.prepare()
	return http.NewResponseController(w.ResponseWriter).Hijack()
}
