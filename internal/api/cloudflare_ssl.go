package api

import (
	"net/http"
	"strings"

	"kalyx/internal/cloudflare"
)

func (s *Server) cfGetSSL(w http.ResponseWriter, r *http.Request, rawID string) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if !s.cfModuleOn(w, r) {
		return
	}
	var state cloudflare.SSLState
	err = s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, err := s.cfStore().GetCFZone(r.Context(), zoneID)
		if err != nil {
			return err
		}
		token, err := s.cfZoneToken(r.Context(), zone)
		if err != nil {
			return err
		}
		state, err = s.cfClient().GetSSL(r.Context(), token, zone.CFZoneID)
		if err != nil {
			msg := cloudflare.RedactToken(err.Error(), token)
			token = ""
			return &cloudflare.APIError{Message: msg}
		}
		token = ""
		return nil
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfSSLView(state))
}

func (s *Server) cfPatchSSL(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var req struct {
		Mode      string `json:"mode"`
		Automatic string `json:"automatic"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	automatic := strings.ToLower(strings.TrimSpace(req.Automatic))
	if (mode == "") == (automatic == "") {
		writeCFCallErr(w, errCFSSLMode)
		return
	}
	if mode != "" && !cfSSLModeOK(mode) {
		writeCFCallErr(w, errCFSSLMode)
		return
	}
	if automatic != "" && automatic != "auto" && automatic != "custom" {
		writeCFCallErr(w, errCFSSLMode)
		return
	}
	if !s.cfModuleOn(w, r) {
		return
	}
	var state cloudflare.SSLState
	changed := false
	err = s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, err := s.cfStore().GetCFZone(r.Context(), zoneID)
		if err != nil {
			return err
		}
		token, err := s.cfZoneToken(r.Context(), zone)
		if err != nil {
			return err
		}
		current, err := s.cfClient().GetSSL(r.Context(), token, zone.CFZoneID)
		if err != nil {
			msg := cloudflare.RedactToken(err.Error(), token)
			token = ""
			return &cloudflare.APIError{Message: msg}
		}
		if !current.Editable {
			token = ""
			return errCFSSLLocked
		}
		if mode != "" {
			if current.Mode == mode && current.Automatic != "auto" {
				state = current
				token = ""
				return nil
			}
			if current.Automatic == "auto" {
				if err := s.cfClient().SetSSLAutomatic(r.Context(), token, zone.CFZoneID, "custom"); err != nil {
					msg := cloudflare.RedactToken(err.Error(), token)
					token = ""
					return &cloudflare.APIError{Message: msg}
				}
				current.Automatic = "custom"
				changed = true
			}
			if current.Mode != mode {
				if err := s.cfClient().SetSSLMode(r.Context(), token, zone.CFZoneID, mode); err != nil {
					msg := cloudflare.RedactToken(err.Error(), token)
					token = ""
					return &cloudflare.APIError{Message: msg}
				}
				current.Mode = mode
				changed = true
			}
			state = current
			token = ""
			return nil
		}
		if current.Automatic == automatic {
			state = current
			token = ""
			return nil
		}
		if err := s.cfClient().SetSSLAutomatic(r.Context(), token, zone.CFZoneID, automatic); err != nil {
			msg := cloudflare.RedactToken(err.Error(), token)
			token = ""
			return &cloudflare.APIError{Message: msg}
		}
		current.Automatic = automatic
		changed = true
		state = current
		token = ""
		return nil
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	if changed {
		s.auditCF(r.Context(), &user, r, "CF_SSL_UPDATE", "cf_zone", rawID, map[string]any{
			"mode":             state.Mode,
			"automatic":        state.Automatic,
			"dns_pool_write":   false,
			"server_ssl_write": false,
		})
	}
	writeJSON(w, http.StatusOK, cfSSLView(state))
}

func cfSSLView(state cloudflare.SSLState) map[string]any {
	return map[string]any{
		"mode":      state.Mode,
		"automatic": state.Automatic,
		"editable":  state.Editable,
	}
}

func cfSSLModeOK(mode string) bool {
	switch mode {
	case "off", "flexible", "full", "strict":
		return true
	default:
		return false
	}
}
