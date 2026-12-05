package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentvault/core/internal/capturekey"
)

func TestIntegrityCaptureRejectsChangedOrEditedPayload(t *testing.T) {
	vault, db := setupTestVault(t)
	defer db.Close()
	token := strings.Repeat("a", 32)
	srv, err := NewPrivateServer(vault, db, token)
	if err != nil {
		t.Fatal(err)
	}
	srv.RegisterRoutes()
	handler := srv.authMiddleware(srv.mux)
	submit := func(body, version string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/capture", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-AgentVault-Token", token)
		if version != "" {
			req.Header.Set("X-AgentVault-Receipt", version)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		var result map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return w.Code, result
	}
	body := `{"type":"dev-plane.task.created","title":"Fixture","text":"original","project":"factory","tags":["dev-plane"],"external_id":"fixture-integrity"}`
	expected := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	status, first := submit(body, "sha256-v1")
	if status != 200 || first["payload_sha256"] != expected {
		t.Fatalf("missing integrity acknowledgement: %d %v", status, first)
	}
	status, replay := submit(body, "sha256-v1")
	if status != 200 || replay["idempotent"] != true || replay["payload_sha256"] != expected {
		t.Fatalf("replay: %d %v", status, replay)
	}
	changed := strings.Replace(body, "original", "changed", 1)
	if status, _ = submit(changed, "sha256-v1"); status != 409 {
		t.Fatalf("changed payload status=%d", status)
	}
	path := filepath.Join(vault, filepath.FromSlash(capturekey.CanonicalPath("fixture-integrity")))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(strings.Replace(string(data), "original", "edited", 1)), 0644); err != nil {
		t.Fatal(err)
	}
	if status, _ = submit(body, "sha256-v1"); status != 409 {
		t.Fatalf("edited capture status=%d", status)
	}
	if status, _ = submit(body, "unknown"); status != 400 {
		t.Fatalf("unsupported protocol status=%d", status)
	}
	if status, _ = submit(body+"{}", "sha256-v1"); status != 400 {
		t.Fatalf("trailing JSON status=%d", status)
	}
	// Legacy semantics remain intact, even if a keyed capture has different contents.
	if status, _ = submit(changed, ""); status != 200 {
		t.Fatalf("legacy status=%d", status)
	}
}
