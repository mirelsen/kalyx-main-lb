package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const panelNewsStateKey = "panel_news_v1"

type panelNewsItem struct {
	ID        string `json:"id"`
	Message   string `json:"message"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type panelNewsState struct {
	Items      []panelNewsItem `json:"items"`
	ScrollSec  int             `json:"scroll_sec"`
	RefreshSec int             `json:"refresh_sec"`
}

func newPanelNewsID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return strings.ReplaceAll(time.Now().UTC().Format("20060102150405.000000000"), ".", "")
	}
	return hex.EncodeToString(buf)
}

func defaultPanelNewsState() panelNewsState {
	return panelNewsState{
		Items:      []panelNewsItem{},
		ScrollSec:  28,
		RefreshSec: 60,
	}
}

func clampNewsSetting(v, minV, maxV, defV int) int {
	if v <= 0 {
		v = defV
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func normalizePanelNewsState(in panelNewsState) panelNewsState {
	out := panelNewsState{
		Items:      make([]panelNewsItem, 0, len(in.Items)),
		ScrollSec:  clampNewsSetting(in.ScrollSec, 8, 120, 28),
		RefreshSec: clampNewsSetting(in.RefreshSec, 15, 600, 60),
	}
	seen := map[string]bool{}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, item := range in.Items {
		msg := strings.TrimSpace(item.Message)
		if msg == "" {
			continue
		}
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = newPanelNewsID()
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		created := strings.TrimSpace(item.CreatedAt)
		if created == "" {
			created = now
		}
		updated := strings.TrimSpace(item.UpdatedAt)
		if updated == "" {
			updated = created
		}
		out.Items = append(out.Items, panelNewsItem{
			ID:        id,
			Message:   msg,
			Enabled:   item.Enabled,
			CreatedAt: created,
			UpdatedAt: updated,
		})
	}
	return out
}

func (s *Server) loadPanelNewsState(ctx context.Context) (panelNewsState, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, panelNewsStateKey)
	if err != nil {
		return panelNewsState{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return defaultPanelNewsState(), nil
	}
	var state panelNewsState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return defaultPanelNewsState(), nil
	}
	return normalizePanelNewsState(state), nil
}

func (s *Server) savePanelNewsState(ctx context.Context, state panelNewsState) error {
	state = normalizePanelNewsState(state)
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, panelNewsStateKey, string(raw))
}

func (s *Server) activePanelNewsItems(ctx context.Context) ([]panelNewsItem, error) {
	state, err := s.loadPanelNewsState(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]panelNewsItem, 0, len(state.Items))
	for _, item := range state.Items {
		if !item.Enabled {
			continue
		}
		if strings.TrimSpace(item.Message) == "" {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *Server) handlePanelNews(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || (user.Role != RoleAdmin && user.Role != RoleReseller && user.Role != RoleSubreseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	items, err := s.activePanelNewsItems(r.Context())
	if err != nil {
		http.Error(w, "failed to load news", http.StatusInternalServerError)
		return
	}
	state, _ := s.loadPanelNewsState(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"scroll_sec":  state.ScrollSec,
		"refresh_sec": state.RefreshSec,
	})
}

func (s *Server) handleAdminToolsNews(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadPanelNewsState(r.Context())
		if err != nil {
			http.Error(w, "failed to load news", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, state)
	case http.MethodPost:
		var req struct {
			Items      []panelNewsItem `json:"items"`
			ScrollSec  int             `json:"scroll_sec"`
			RefreshSec int             `json:"refresh_sec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		prev, _ := s.loadPanelNewsState(r.Context())
		if req.ScrollSec <= 0 {
			req.ScrollSec = prev.ScrollSec
		}
		if req.RefreshSec <= 0 {
			req.RefreshSec = prev.RefreshSec
		}
		prevByID := map[string]panelNewsItem{}
		for _, item := range prev.Items {
			prevByID[item.ID] = item
		}
		now := time.Now().UTC().Format(time.RFC3339)
		nextItems := make([]panelNewsItem, 0, len(req.Items))
		for _, item := range req.Items {
			msg := strings.TrimSpace(item.Message)
			if msg == "" {
				continue
			}
			id := strings.TrimSpace(item.ID)
			created := now
			if old, ok := prevByID[id]; ok {
				created = old.CreatedAt
				if created == "" {
					created = now
				}
			} else {
				id = newPanelNewsID()
			}
			nextItems = append(nextItems, panelNewsItem{
				ID:        id,
				Message:   msg,
				Enabled:   item.Enabled,
				CreatedAt: created,
				UpdatedAt: now,
			})
		}
		if err := s.savePanelNewsState(r.Context(), panelNewsState{
			Items:      nextItems,
			ScrollSec:  req.ScrollSec,
			RefreshSec: req.RefreshSec,
		}); err != nil {
			http.Error(w, "failed to save news", http.StatusInternalServerError)
			return
		}
		state, _ := s.loadPanelNewsState(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"items":       state.Items,
			"scroll_sec":  state.ScrollSec,
			"refresh_sec": state.RefreshSec,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
