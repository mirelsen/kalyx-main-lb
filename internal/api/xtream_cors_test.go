package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestXtreamCORSOnPublicXtreamRoutes(t *testing.T) {
	s := &Server{mux: http.NewServeMux()}
	s.routes()

	for _, path := range []string{"/player_api.php", "/panel_api.php", "/get.php", "/get_xtream.php"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s GET status=%d body=%q", path, rr.Code, rr.Body.String())
		}
		if !strings.Contains(rr.Body.String(), "missing username/password") {
			t.Fatalf("%s GET body=%q", path, rr.Body.String())
		}
		if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("%s GET ACAO=%q", path, got)
		}
	}

	for _, path := range []string{"/player_api.php", "/panel_api.php", "/get.php", "/get_xtream.php", "/xmltv.php"} {
		req := httptest.NewRequest(http.MethodOptions, path, nil)
		req.Header.Set("Origin", "http://titanos.smartoneapp.com")
		req.Header.Set("Access-Control-Request-Method", "GET")
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		if rr.Code != http.StatusNoContent {
			t.Fatalf("%s OPTIONS status=%d body=%q", path, rr.Code, rr.Body.String())
		}
		if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("%s OPTIONS ACAO=%q", path, got)
		}
		if rr.Body.Len() != 0 {
			t.Fatalf("%s OPTIONS body=%q", path, rr.Body.String())
		}
	}
}

func TestXtreamCORSDoesNotAffectPanelOrPlayback(t *testing.T) {
	s := &Server{mux: http.NewServeMux()}
	s.routes()

	panel := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	panelRR := httptest.NewRecorder()
	s.Handler().ServeHTTP(panelRR, panel)
	if panelRR.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("panel ACAO=%q", panelRR.Header().Get("Access-Control-Allow-Origin"))
	}

	live := httptest.NewRequest(http.MethodGet, "/live/not-a-token/1", nil)
	liveRR := httptest.NewRecorder()
	s.Handler().ServeHTTP(liveRR, live)
	if liveRR.Code != http.StatusUnauthorized {
		t.Fatalf("live status=%d body=%q", liveRR.Code, liveRR.Body.String())
	}
	if liveRR.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("live ACAO=%q", liveRR.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestGatewayAuthzAllowsXtreamCORSPreflight(t *testing.T) {
	s := &Server{}

	okReq := httptest.NewRequest(http.MethodGet, "/api/internal/security/authz", nil)
	okReq.Header.Set("X-Original-URI", "/player_api.php?username=demo&password=demo")
	okReq.Header.Set("X-Original-Method", "OPTIONS")
	okRR := httptest.NewRecorder()
	s.handleInternalSecurityAuthz(okRR, okReq)
	if okRR.Code != http.StatusOK {
		t.Fatalf("xtream preflight status=%d body=%q", okRR.Code, okRR.Body.String())
	}

	optReq := httptest.NewRequest(http.MethodOptions, "/api/internal/security/authz", nil)
	optReq.Header.Set("X-Original-URI", "/get.php?username=demo&password=demo")
	optReq.Header.Set("X-Original-Method", "OPTIONS")
	optRR := httptest.NewRecorder()
	s.handleInternalSecurityAuthz(optRR, optReq)
	if optRR.Code != http.StatusOK {
		t.Fatalf("xtream OPTIONS authz status=%d body=%q", optRR.Code, optRR.Body.String())
	}

	denyReq := httptest.NewRequest(http.MethodOptions, "/api/internal/security/authz", nil)
	denyReq.Header.Set("X-Original-URI", "/api/lines")
	denyReq.Header.Set("X-Original-Method", "OPTIONS")
	denyRR := httptest.NewRecorder()
	s.handleInternalSecurityAuthz(denyRR, denyReq)
	if denyRR.Code != http.StatusMethodNotAllowed {
		t.Fatalf("panel OPTIONS authz status=%d body=%q", denyRR.Code, denyRR.Body.String())
	}

	putReq := httptest.NewRequest(http.MethodPut, "/api/internal/security/authz", nil)
	putRR := httptest.NewRecorder()
	s.handleInternalSecurityAuthz(putRR, putReq)
	if putRR.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT authz status=%d body=%q", putRR.Code, putRR.Body.String())
	}
}
