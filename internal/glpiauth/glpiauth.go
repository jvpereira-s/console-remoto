// Package glpiauth signs technicians in with their GLPI user name and password
// (07/12/2026): one login per technician, the same as in the Central de
// Chamados, and no second password to keep in step.
//
// The panel never stores the password. Each login asks GLPI's REST API
// (initSession with HTTP Basic), reads who signed in (getFullSession) and
// closes that GLPI session (killSession). The first good login creates the
// panel user, linked by GLPI user id ("glpi:<id>" in ldap_dn, is_ldap = 1, so
// the panel never treats it as a local account). Later logins refresh its
// display name. A user disabled or removed in GLPI can no longer sign in.
//
// Only GLPI users whose active profile uses the standard interface
// ("central") are accepted: a Self-Service account (the public form's, or a
// customer's) is refused even with the right password.
package glpiauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bropines/rdpanel/internal/store"
)

// DNPrefix marks the panel users this package links (users.ldap_dn).
const DNPrefix = "glpi:"

var (
	// ErrInvalidCredentials: GLPI refused the user name or password.
	ErrInvalidCredentials = errors.New("glpi: invalid credentials")
	// ErrNotTechnician: the GLPI profile is Self-Service, not a technician's.
	ErrNotTechnician = errors.New("glpi: profile is not a technician profile")
	// ErrLocalAccount: a local panel account already uses this user name.
	ErrLocalAccount = errors.New("glpi: user name belongs to a local panel account")
	// ErrInvalidUsername: the GLPI login is not a valid panel user name.
	ErrInvalidUsername = errors.New("glpi: login is not a valid panel user name")
	// ErrUnavailable: GLPI did not answer as expected.
	ErrUnavailable = errors.New("glpi: unavailable")
)

// Options configure a Service.
type Options struct {
	Store *store.Store
	// URL is the GLPI base URL (where apirest.php lives).
	URL string
	// AppToken is sent as App-Token when set.
	AppToken string
	// UserGroup names the panel user group new users join ("" = none).
	UserGroup string
	// Profiles, when not empty, are the only GLPI profile names allowed.
	Profiles []string
	// HTTP is the client used to reach GLPI (default: 15 s timeout).
	HTTP *http.Client
	Log  *slog.Logger
}

// Service checks credentials against GLPI and provisions panel users.
type Service struct {
	st        *store.Store
	api       string
	appToken  string
	userGroup string
	profiles  []string
	http      *http.Client
	log       *slog.Logger
}

// New returns a Service, or nil when opts.URL is empty (GLPI login off).
func New(opts Options) *Service {
	if strings.TrimSpace(opts.URL) == "" {
		return nil
	}
	h := opts.HTTP
	if h == nil {
		h = &http.Client{
			Timeout: 15 * time.Second,
			// Credentials go only to the configured address.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		st:        opts.Store,
		api:       strings.TrimRight(strings.TrimSpace(opts.URL), "/") + "/apirest.php",
		appToken:  opts.AppToken,
		userGroup: strings.TrimSpace(opts.UserGroup),
		profiles:  opts.Profiles,
		http:      h,
		log:       log,
	}
}

// Identity is who GLPI says signed in.
type Identity struct {
	ID          int64
	Login       string
	DisplayName string
	Profile     string
}

// Authenticate checks username/password with GLPI and returns the linked
// panel user, creating it on the first login.
func (s *Service) Authenticate(ctx context.Context, username, password string) (*store.User, error) {
	id, err := s.Check(ctx, username, password)
	if err != nil {
		return nil, err
	}
	return s.provision(ctx, id)
}

// Check asks GLPI whether username/password are valid for a technician.
func (s *Service) Check(ctx context.Context, username, password string) (*Identity, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" || strings.ContainsAny(username, ":\r\n") {
		return nil, ErrInvalidCredentials
	}
	basic := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
	code, body, err := s.call(ctx, "/initSession", map[string]string{"Authorization": "Basic " + basic})
	if err != nil {
		return nil, err
	}
	var start struct {
		SessionToken string `json:"session_token"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &start) != nil || start.SessionToken == "" {
		// GLPI answers 401 with ERROR_GLPI_LOGIN for a bad password, a
		// disabled or unknown user; 400 when the login form is off.
		if code == http.StatusUnauthorized || code == http.StatusBadRequest {
			return nil, ErrInvalidCredentials
		}
		s.log.WarnContext(ctx, "glpi initSession failed", "status", code)
		return nil, fmt.Errorf("%w: initSession status %d", ErrUnavailable, code)
	}
	sess := map[string]string{"Session-Token": start.SessionToken}
	defer func() {
		// The GLPI session is only needed for the next call.
		kctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _, _ = s.call(kctx, "/killSession", sess)
	}()

	code, body, err = s.call(ctx, "/getFullSession", sess)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("%w: getFullSession status %d", ErrUnavailable, code)
	}
	var full struct {
		Session struct {
			ID            json.RawMessage `json:"glpiID"`
			Name          string          `json:"glpiname"`
			FriendlyName  string          `json:"glpifriendlyname"`
			ActiveProfile struct {
				Name      string `json:"name"`
				Interface string `json:"interface"`
			} `json:"glpiactiveprofile"`
		} `json:"session"`
	}
	if err := json.Unmarshal(body, &full); err != nil {
		return nil, fmt.Errorf("%w: getFullSession: %v", ErrUnavailable, err)
	}
	glpiID, err := parseID(full.Session.ID)
	if err != nil || glpiID <= 0 || full.Session.Name == "" {
		return nil, fmt.Errorf("%w: getFullSession without user", ErrUnavailable)
	}
	if full.Session.ActiveProfile.Interface != "central" || !s.profileAllowed(full.Session.ActiveProfile.Name) {
		s.log.InfoContext(ctx, "glpi login refused: not a technician profile",
			"glpi_id", glpiID, "profile", full.Session.ActiveProfile.Name)
		return nil, ErrNotTechnician
	}
	display := strings.TrimSpace(full.Session.FriendlyName)
	if display == "" {
		display = full.Session.Name
	}
	return &Identity{ID: glpiID, Login: full.Session.Name, DisplayName: display,
		Profile: full.Session.ActiveProfile.Name}, nil
}

// profileAllowed reports whether the GLPI profile may sign in.
func (s *Service) profileAllowed(name string) bool {
	if len(s.profiles) == 0 {
		return true
	}
	for _, p := range s.profiles {
		if strings.EqualFold(strings.TrimSpace(name), p) {
			return true
		}
	}
	return false
}

// parseID accepts glpiID as a JSON number or string (GLPI versions differ).
func parseID(raw json.RawMessage) (int64, error) {
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, nil
	}
	var str string
	if err := json.Unmarshal(raw, &str); err != nil {
		return 0, err
	}
	return strconv.ParseInt(str, 10, 64)
}

func (s *Service) call(ctx context.Context, path string, headers map[string]string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.api+path, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.appToken != "" {
		req.Header.Set("App-Token", s.appToken)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		s.log.WarnContext(ctx, "glpi unreachable", "path", path, "err", err)
		return 0, nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return resp.StatusCode, body, nil
}

// provision returns the panel user linked to id, creating or refreshing it.
func (s *Service) provision(ctx context.Context, id *Identity) (*store.User, error) {
	dn := DNPrefix + strconv.FormatInt(id.ID, 10)
	u, err := s.st.Users.GetByLDAPDN(ctx, dn)
	switch {
	case err == nil:
		if !u.IsLDAP {
			return nil, ErrLocalAccount
		}
		if u.DisplayName != id.DisplayName {
			u.DisplayName = id.DisplayName
			if err := s.st.Users.Update(ctx, u); err != nil {
				return nil, fmt.Errorf("glpi: update user: %w", err)
			}
		}
		return u, nil
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}

	if !store.ValidUsername(id.Login) {
		s.log.WarnContext(ctx, "glpi login refused: GLPI login is not a valid panel user name", "glpi_id", id.ID)
		return nil, ErrInvalidUsername
	}
	if _, err := s.st.Users.GetByUsername(ctx, id.Login); err == nil {
		// Never take over an account the panel already has (the shared
		// admin, a user created by hand or by LDAP).
		s.log.WarnContext(ctx, "glpi login refused: a panel account already uses this user name",
			"username", id.Login, "glpi_id", id.ID)
		return nil, ErrLocalAccount
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	nu := &store.User{
		Username:    id.Login,
		DisplayName: id.DisplayName,
		Role:        store.RoleUser,
		Status:      store.UserActive,
		IsLDAP:      true,
		LDAPDN:      dn,
	}
	if s.userGroup != "" {
		g, err := s.st.UserGroups.GetByName(ctx, s.userGroup)
		if err != nil {
			s.log.WarnContext(ctx, "glpi: user group not found; user created without a group",
				"group", s.userGroup, "err", err)
		} else {
			nu.UserGroupID = &g.ID
		}
	}
	if err := s.st.Users.Create(ctx, nu); err != nil {
		return nil, fmt.Errorf("glpi: create user: %w", err)
	}
	s.log.InfoContext(ctx, "glpi user provisioned", "username", nu.Username, "glpi_id", id.ID)
	return nu, nil
}

// Authenticator is what the login handlers need (the LDAP service has it).
type Authenticator interface {
	Authenticate(ctx context.Context, username, password string) (*store.User, error)
}

// Chain asks GLPI first, then LDAP. A user linked to GLPI is never checked by
// LDAP, and an LDAP user never by GLPI.
type Chain struct {
	Store *store.Store
	GLPI  *Service
	LDAP  Authenticator
}

// Authenticate implements Authenticator.
func (c Chain) Authenticate(ctx context.Context, username, password string) (*store.User, error) {
	existing, err := c.Store.Users.GetByUsername(ctx, strings.TrimSpace(username))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	glpiUser := existing != nil && strings.HasPrefix(existing.LDAPDN, DNPrefix)
	if c.GLPI != nil && (existing == nil || glpiUser) {
		u, err := c.GLPI.Authenticate(ctx, username, password)
		if err == nil || glpiUser || c.LDAP == nil {
			return u, err
		}
	}
	if c.LDAP == nil || glpiUser {
		return nil, ErrInvalidCredentials
	}
	return c.LDAP.Authenticate(ctx, username, password)
}
