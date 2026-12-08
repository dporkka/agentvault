package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPrivateServerRequiresTokenForEveryRoute(t *testing.T) {
	vault, database := setupTestVault(t)
	defer database.Close()
	token := strings.Repeat("a", 32)
	srv, err := NewPrivateServer(vault, database, token)
	if err != nil {
		t.Fatal(err)
	}
	srv.RegisterRoutes()
	handler := srv.corsMiddleware(srv.authMiddleware(srv.mux))
	for _, route := range []struct{ method, path string }{
		{"GET", "/health"}, {"GET", "/auth/verify"}, {"GET", "/vault/status"},
		{"GET", "/search?q=test"}, {"GET", "/notes/note_2024_01_15_123"},
		{"GET", "/projects"}, {"GET", "/graph"}, {"GET", "/conversations"},
		{"HEAD", "/health"}, {"POST", "/capture"},
	} {
		for _, supplied := range []string{"", strings.Repeat("b", 32)} {
			req := httptest.NewRequest(route.method, route.path, nil)
			req.Header.Set("X-AgentVault-Token", supplied)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s %s with invalid token: %d", route.method, route.path, w.Code)
			}
		}
	}
	req := httptest.NewRequest("GET", "/search?q=test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Test Note") {
		t.Fatalf("authenticated search failed: %d", w.Code)
	}
	req = httptest.NewRequest("POST", "/capture", strings.NewReader(`{"title":"Private fixture","text":"test","external_id":"private-test"}`))
	req.Header.Set("X-AgentVault-Token", token)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("authenticated capture failed: %d", w.Code)
	}
}

func TestPrivateServerRejectsAnotherVaultToken(t *testing.T) {
	vault, database := setupTestVault(t)
	defer database.Close()
	srv, err := NewPrivateServer(vault, database, strings.Repeat("b", 32))
	if err != nil {
		t.Fatal(err)
	}
	srv.RegisterRoutes()
	req := httptest.NewRequest("GET", "/search?q=test", nil)
	req.Header.Set("X-AgentVault-Token", strings.Repeat("a", 32))
	w := httptest.NewRecorder()
	srv.authMiddleware(srv.mux).ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("foreign token accepted: %d", w.Code)
	}
}

func TestPrivateServerRejectsInvalidTokens(t *testing.T) {
	for _, token := range []string{"", "short", strings.Repeat("a", 32) + "\n"} {
		if _, err := NewPrivateServer("", nil, token); err == nil {
			t.Fatal("invalid private server token accepted")
		}
	}
}

func TestPrivateServerRejectsNonLoopbackListener(t *testing.T) {
	vault, database := setupTestVault(t)
	defer database.Close()
	srv, err := NewPrivateServer(vault, database, strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"0.0.0.0:0", "[::]:0", "localhost:0"} {
		if err := srv.validateListenAddress(address); err == nil {
			t.Errorf("private listener admitted non-literal-loopback address %q", address)
		}
	}
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		if err := srv.validateListenAddress(address); err != nil {
			t.Errorf("private listener rejected loopback address %q: %v", address, err)
		}
	}
}
