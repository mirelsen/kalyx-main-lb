package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"kalyx/internal/config"
	"kalyx/internal/storage"
)

func TestAuthMiddlewarePanelBasicAuth(t *testing.T) {
	original := authenticatePanelUser
	t.Cleanup(func() { authenticatePanelUser = original })
	authenticatePanelUser = func(_ *Server, _ context.Context, username, password string) (storage.AuthUser, error) {
		if password != "secret" {
			return storage.AuthUser{}, errors.New("invalid credentials")
		}
		switch username {
		case "admin":
			return storage.AuthUser{ID: 10, Username: "admin", Role: "ADMIN", OwnerResellerID: 0}, nil
		case "reseller":
			return storage.AuthUser{ID: 20, Username: "reseller", Role: "RESELLER", OwnerResellerID: 20}, nil
		case "sub":
			return storage.AuthUser{ID: 30, Username: "sub", Role: "SUBRESELLER", OwnerResellerID: 15}, nil
		default:
			return storage.AuthUser{}, errors.New("invalid credentials")
		}
	}

	s := &Server{cfg: config.Config{PanelBasicAuthExplicit: true, PanelAllowBasicAuth: true}}
	protected := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := userFromContext(r.Context())
		if !ok {
			http.Error(w, "missing user", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Test-Role", string(user.Role))
		w.Header().Set("X-Test-User-ID", strconv.FormatInt(user.ID, 10))
		w.Header().Set("X-Test-Owner", strconv.FormatInt(user.OwnerResellerID, 10))
		w.WriteHeader(http.StatusOK)
	}))

	denied := []struct {
		name string
		set  func(r *http.Request)
	}{
		{name: "missing authorization", set: func(*http.Request) {}},
		{name: "bearer plus admin role headers", set: func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer not-a-session")
			r.Header.Set("X-Role", "ADMIN")
			r.Header.Set("X-User-ID", "1")
			r.Header.Set("X-Owner-Reseller-ID", "0")
		}},
		{name: "arbitrary token plus admin role headers", set: func(r *http.Request) {
			r.Header.Set("Authorization", "Token anything")
			r.Header.Set("X-Role", "ADMIN")
			r.Header.Set("X-User-ID", "1")
		}},
		{name: "basic invalid plus admin role headers", set: func(r *http.Request) {
			r.SetBasicAuth("admin", "wrong-password")
			r.Header.Set("X-Role", "ADMIN")
			r.Header.Set("X-User-ID", "1")
			r.Header.Set("X-Owner-Reseller-ID", "0")
		}},
	}
	for _, tc := range denied {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/admin/servers", nil)
			tc.set(req)
			rr := httptest.NewRecorder()
			protected.ServeHTTP(rr, req)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("status=%d role=%q body=%q", rr.Code, rr.Header().Get("X-Test-Role"), rr.Body.String())
			}
			if rr.Header().Get("X-Test-Role") != "" {
				t.Fatalf("rejected request reached the handler as %s", rr.Header().Get("X-Test-Role"))
			}
		})
	}

	allowed := []struct {
		name        string
		username    string
		role        string
		userID      string
		ownerID     string
		headerRole  string
		headerUser  string
		headerOwner string
	}{
		{name: "basic valid admin", username: "admin", role: "ADMIN", userID: "10", ownerID: "0", headerRole: "RESELLER", headerUser: "999", headerOwner: "77"},
		{name: "basic valid reseller", username: "reseller", role: "RESELLER", userID: "20", ownerID: "20", headerRole: "ADMIN", headerUser: "1", headerOwner: "0"},
		{name: "basic valid subreseller", username: "sub", role: "SUBRESELLER", userID: "30", ownerID: "15", headerRole: "ADMIN", headerUser: "1", headerOwner: "0"},
		{name: "role escalation header ignored", username: "reseller", role: "RESELLER", userID: "20", ownerID: "20", headerRole: "ADMIN", headerUser: "1", headerOwner: "1"},
	}
	for _, tc := range allowed {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
			req.SetBasicAuth(tc.username, "secret")
			req.Header.Set("X-Role", tc.headerRole)
			req.Header.Set("X-User-ID", tc.headerUser)
			req.Header.Set("X-Owner-Reseller-ID", tc.headerOwner)
			rr := httptest.NewRecorder()
			protected.ServeHTTP(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("status=%d body=%q", rr.Code, rr.Body.String())
			}
			if rr.Header().Get("X-Test-Role") != tc.role || rr.Header().Get("X-Test-User-ID") != tc.userID || rr.Header().Get("X-Test-Owner") != tc.ownerID {
				t.Fatalf("identity role=%s id=%s owner=%s, want role=%s id=%s owner=%s",
					rr.Header().Get("X-Test-Role"), rr.Header().Get("X-Test-User-ID"), rr.Header().Get("X-Test-Owner"),
					tc.role, tc.userID, tc.ownerID)
			}
		})
	}
}
