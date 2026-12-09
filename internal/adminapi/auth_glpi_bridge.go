package adminapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/bropines/rdpanel/internal/glpiauth"
	"github.com/bropines/rdpanel/internal/httpx"
	"github.com/bropines/rdpanel/internal/loginlog"
	"github.com/bropines/rdpanel/internal/metrics"
)

const bridgeStateCookie = "rdpanel_glpi_state"

type bridgeContextKey struct{}

func bridgeBinding(ctx context.Context) string {
	binding, _ := ctx.Value(bridgeContextKey{}).(string)
	return binding
}

func withBridgeBinding(r *http.Request, binding string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), bridgeContextKey{}, binding))
}

func (c *authCore) setBridgeState(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: bridgeStateCookie, Value: value, Path: c.sess.cookiePath, MaxAge: age,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

func (c *authCore) handleGLPIStart(w http.ResponseWriter, r *http.Request) {
	if c.d.GLPIBridge == nil {
		httpx.NotFound(w, r)
		return
	}
	var stateBytes [32]byte
	if _, err := rand.Read(stateBytes[:]); err != nil {
		internalError(w)
		return
	}
	state := hex.EncodeToString(stateBytes[:])
	c.setBridgeState(w, state, int((10*time.Minute)/time.Second))
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, urlResponse{URL: "/plugins/centralmarcas/front/ponte.php?destino=console&estado=" + state})
}

func (c *authCore) handleGLPIExchange(w http.ResponseWriter, r *http.Request) {
	if c.d.GLPIBridge == nil {
		httpx.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Code string `json:"codigo"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	state, err := r.Cookie(bridgeStateCookie)
	c.setBridgeState(w, "", -1)
	if err != nil {
		httpx.WriteError(w, http.StatusUnauthorized, "glpi_bridge", "GLPI login state missing")
		return
	}
	ipKey := limitIP + httpx.ClientIPKey(r)
	if ok, wait := c.allow(ipKey); !ok {
		rateLimited(w, wait)
		return
	}
	user, binding, err := c.d.GLPIBridge.Exchange(r, input.Code, state.Value)
	if errors.Is(err, glpiauth.ErrUnavailable) {
		httpx.WriteError(w, http.StatusServiceUnavailable, "glpi_bridge", "GLPI login unavailable")
		return
	}
	if err != nil || user == nil || !user.IsActive() || binding == "" {
		c.fail(ipKey)
		httpx.WriteError(w, http.StatusUnauthorized, "glpi_bridge", "GLPI login rejected")
		return
	}
	r = withBridgeBinding(r, binding)
	ctx := r.Context()
	enrolled, err := c.totp.enrolled(ctx, user.ID)
	if err != nil {
		internalError(w)
		return
	}
	if enrolled {
		if _, _, err := c.sess.create(ctx, w, r, user, true); err != nil {
			internalError(w)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, loginResponse{MFARequired: true, MFAMethods: c.mfaMethods(ctx, user.ID)})
		return
	}
	email, err := c.emailFactorRequired(r, user)
	if err != nil {
		internalError(w)
		return
	}
	if email {
		if err := c.mail.SendLoginCode(ctx, user, httpx.ClientIPString(r)); err != nil {
			c.writeMailError(w, r, err)
			return
		}
		if _, _, err := c.sess.create(ctx, w, r, user, true); err != nil {
			internalError(w)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, loginResponse{MFARequired: true, MFAMethods: []string{mfaMethodEmail},
			EmailHint: loginEmailHint(user)})
		return
	}
	c.completeLogin(w, r, user, loginlog.MethodWebAuth, metrics.MethodWebAuth, ipKey)
}

func bridgeMFAMethod(r *http.Request, standard string) string {
	if bridgeBinding(r.Context()) != "" {
		return loginlog.MethodWebAuth
	}
	return standard
}
