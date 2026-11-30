package web

import (
	"bytes"
	"html"
	"net/url"
	"strings"
)

// BasePath is configured by the operator, never by an untrusted forwarded header.
func BasePath(publicURL string) string {
	u, err := url.Parse(publicURL)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.Path, "/")
}

// BaseHTML makes every entry point and its Vite assets work below a proxy prefix.
func BaseHTML(b []byte, prefix string) []byte {
	base := html.EscapeString(prefix + "/")
	b = bytes.Replace(b, []byte("<head>"), []byte(`<head><base href="`+base+`">`), 1)
	for _, attr := range []string{`src="`, `href="`} {
		b = bytes.ReplaceAll(b, []byte(attr+`./assets/`), []byte(attr+base+`assets/`))
		// Only local absolute URLs; protocol-relative URLs are left alone.
		for _, resource := range []string{"assets/", "favicon.svg", "favicon-32.png", "api/v1/docs/assets/", "s/assets/", "s/favicon.svg"} {
			b = bytes.ReplaceAll(b, []byte(attr+"/"+resource), []byte(attr+html.EscapeString(prefix)+"/"+resource))
		}
	}
	b = bytes.ReplaceAll(b, []byte(`href="/"`), []byte(`href="`+base+`"`))
	return b
}

// WithBasePath returns a copy; handlers remain safe for concurrent requests.
func (s *SPA) WithBasePath(prefix string) *SPA {
	return &SPA{fsys: s.fsys, index: BaseHTML(s.index, prefix)}
}
