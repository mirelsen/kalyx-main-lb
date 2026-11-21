package api

import (
	"errors"
	"net/http"
	"strings"

	"kalyx/internal/storage"
)

// Temporary migration path. Delete authenticatePanelBasic before Telegram 2FA
// is enabled. Basic Auth runs only when PANEL_ALLOW_BASIC_AUTH is explicitly
// true. An unset variable leaves it off and does not restore the X-Role
// header fallback removed in ec68409.

var (
	errPanelBasicDisabled = errors.New("panel basic auth disabled")
	errPanelRoleRejected  = errors.New("invalid role")
)

func (s *Server) allowPanelBasicAuth() bool {
	return s.cfg.PanelBasicAuthExplicit && s.cfg.PanelAllowBasicAuth
}

func (s *Server) authenticatePanelBasic(r *http.Request) (RequestUser, bool, error) {
	if !s.allowPanelBasicAuth() {
		return RequestUser{}, false, errPanelBasicDisabled
	}
	username, password, ok := r.BasicAuth()
	if !ok {
		return RequestUser{}, false, nil
	}
	authUser, err := authenticatePanelUser(s, r.Context(), username, password)
	if err != nil {
		return RequestUser{}, false, err
	}
	user, err := requestUserFromAuth(authUser)
	if err != nil {
		return RequestUser{}, false, err
	}
	return user, true, nil
}

// Old UI tabs keep sending Basic Auth from memory. After the new UI sets a
// session cookie, those same-origin requests still work only while Basic Auth
// is explicitly enabled. PANEL_ALLOW_BASIC_AUTH=false, or a missing variable,
// disables this bridge completely. A cross-site request cannot attach that password.
func (s *Server) allowLegacyBasicMutation(r *http.Request, sessionUserID int64, originOK bool) bool {
	if !s.allowPanelBasicAuth() || sessionUserID <= 0 {
		return false
	}
	if !originOK && (strings.TrimSpace(r.Header.Get("Origin")) != "" || strings.TrimSpace(r.Header.Get("Referer")) != "") {
		return false
	}
	user, ok, err := s.authenticatePanelBasic(r)
	if err != nil || !ok {
		return false
	}
	return user.ID == sessionUserID
}

func requestUserFromAuth(authUser storage.AuthUser) (RequestUser, error) {
	role := strings.ToUpper(strings.TrimSpace(authUser.Role))
	if !isValidRole(role) {
		return RequestUser{}, errPanelRoleRejected
	}
	return RequestUser{
		ID:              authUser.ID,
		Role:            Role(role),
		OwnerResellerID: authUser.OwnerResellerID,
	}, nil
}
