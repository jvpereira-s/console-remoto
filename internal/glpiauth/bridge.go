package glpiauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/bropines/rdpanel/internal/store"
)

var (
	bridgeKey        = regexp.MustCompile("^[a-f0-9]{64}$")
	cookieName       = regexp.MustCompile("^[A-Za-z0-9_-]+$")
	cookieID         = regexp.MustCompile("^[A-Za-z0-9,-]{1,256}$")
	ErrBridgeSession = errors.New("glpi: bridge session invalid")
)

type Bridge struct {
	endpoint string
	secret   string
	cookie   string
	client   *http.Client
	service  *Service
}

func NewBridge(service *Service, base, secret, cookie string) *Bridge {
	u, err := url.Parse(base)
	if service == nil || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || !bridgeKey.MatchString(secret) || !cookieName.MatchString(cookie) {
		return nil
	}
	u = u.JoinPath("/plugins/centralmarcas/front/ponte-interna.php")
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		},
	}
	return &Bridge{
		endpoint: u.String(), secret: secret, cookie: cookie, service: service,
		client: &http.Client{
			Transport:     transport,
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

type bridgeResponse struct {
	OK          bool   `json:"ok"`
	ID          int64  `json:"id"`
	Login       string `json:"login"`
	DisplayName string `json:"nome"`
	Profile     string `json:"perfil_nome"`
	Binding     string `json:"vinculo"`
}

func (b *Bridge) call(r *http.Request, op string, headers map[string]string) (bridgeResponse, error) {
	var result bridgeResponse
	c, err := r.Cookie(b.cookie)
	if err != nil || !cookieID.MatchString(c.Value) {
		return result, ErrBridgeSession
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, b.endpoint, nil)
	if err != nil {
		return result, ErrUnavailable
	}
	req.AddCookie(c)
	req.Header.Set("X-Central-Ponte-Secret", b.secret)
	req.Header.Set("X-Central-Ponte-Operacao", op)
	for key, value := range headers {
		req.Header.Set("X-Central-Ponte-"+key, value)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return result, ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return result, ErrBridgeSession
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&result) != nil {
		return result, ErrUnavailable
	}
	return result, nil
}

func (b *Bridge) Exchange(r *http.Request, code, state string) (*store.User, string, error) {
	if !bridgeKey.MatchString(code) || !bridgeKey.MatchString(state) {
		return nil, "", ErrBridgeSession
	}
	res, err := b.call(r, "trocar", map[string]string{"Destino": "console", "Codigo": code, "Estado": state})
	if err != nil {
		return nil, "", err
	}
	if res.ID <= 0 || res.Login == "" || !bridgeKey.MatchString(res.Binding) {
		return nil, "", ErrUnavailable
	}
	if !b.service.profileAllowed(res.Profile) {
		return nil, "", ErrNotTechnician
	}
	user, err := b.service.provision(r.Context(), &Identity{ID: res.ID, Login: res.Login, DisplayName: res.DisplayName, Profile: res.Profile})
	return user, res.Binding, err
}

func (b *Bridge) Validate(r *http.Request, binding string) error {
	return b.check(r, "validar", binding)
}

func (b *Bridge) Logout(r *http.Request, binding string) error {
	return b.check(r, "sair", binding)
}

func (b *Bridge) check(r *http.Request, op, binding string) error {
	if b == nil || !bridgeKey.MatchString(binding) {
		return ErrUnavailable
	}
	res, err := b.call(r, op, map[string]string{"Vinculo": binding})
	if err == nil && !res.OK {
		return ErrUnavailable
	}
	return err
}
