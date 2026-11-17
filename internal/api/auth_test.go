package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Justity/uptime-monitor/internal/config"
)

func TestAPI_RBACAuth(t *testing.T) {
	viewerKey := "viewer-secret-key"
	operatorKey := "operator-secret-key"
	adminKey := "admin-secret-key"

	adminSum := sha256.Sum256([]byte(adminKey))
	auth, err := NewAuthenticator(config.AuthConfig{
		Enabled: true,
		APIKeys: []config.APIKeyConfig{
			{Name: "ci-viewer", Role: "viewer", Key: viewerKey},
			{Name: "oncall-op", Role: "operator", Key: operatorKey},
			{Name: "platform-admin", Role: "admin", KeySHA256: hex.EncodeToString(adminSum[:])},
		},
	})
	if err != nil {
		t.Fatalf("NewAuthenticator() error = %v", err)
	}

	srv, _, _ := setupTestServer(t, func(o *Options) {
		o.Auth = auth
	})

	for _, path := range []string{"/healthz", "/readyz", "/api/v1/status"} {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("public %s status=%d, want 200", path, rec.Code)
		}
	}

	for _, hdr := range []string{"", "Basic abc", "Bearer wrong-key"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/monitors", nil)
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("header %q status=%d, want 401", hdr, rec.Code)
		}
	}

	for _, key := range []string{viewerKey, operatorKey, adminKey} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/monitors", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("viewer route with key %q status=%d, want 200", key, rec.Code)
		}
	}

	h := srv.Handler()
	_ = h
	operatorOnly := srv.requireRole(RoleOperator, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"actor": IdentityFromContext(r.Context()).Name})
	})
	adminOnly := srv.requireRole(RoleAdmin, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"actor": IdentityFromContext(r.Context()).Name})
	})

	checkRole := func(handler http.HandlerFunc, key string, wantCode int) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		handler(rec, req)
		if rec.Code != wantCode {
			t.Fatalf("key=%q got code=%d, want %d", key, rec.Code, wantCode)
		}
	}

	checkRole(operatorOnly, viewerKey, http.StatusForbidden)
	checkRole(operatorOnly, operatorKey, http.StatusOK)
	checkRole(operatorOnly, adminKey, http.StatusOK)

	checkRole(adminOnly, viewerKey, http.StatusForbidden)
	checkRole(adminOnly, operatorKey, http.StatusForbidden)
	checkRole(adminOnly, adminKey, http.StatusOK)
}
