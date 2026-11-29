package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReputationGetRejectsInvalidRole(t *testing.T) {
	cmd := newReputationCmd(&Options{
		ServerURL: "http://127.0.0.1:1",
		Output:    outputJSON,
		Timeout:   100 * time.Millisecond,
	})
	cmd.SetArgs([]string{"get", "0x1111111111111111111111111111111111111111", "--role", "admin"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected invalid role error")
	}
	if !strings.Contains(err.Error(), `invalid --role value "admin" (expected buyer or worker)`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestReputationSyncDoesNotForwardCredentialAcrossRedirect(t *testing.T) {
	token := strings.Repeat("s", 32)
	t.Setenv("ESCROW_ADMIN_TOKEN", token)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/escrows/23/sync-reputation" {
			t.Errorf("followed redirect to %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("missing operator credential on sync request")
		}
		http.Redirect(w, r, "/untrusted", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, _, err := runCLI(t, server.URL, "reputation", "sync", "23")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("expected redirect to stop, got %v", err)
	}
}

func TestReputationSyncPostsToEscrowEndpoint(t *testing.T) {
	token := strings.Repeat("s", 32)
	t.Setenv("ESCROW_ADMIN_TOKEN", token)

	requests := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tx_hash": "0xabc",
		})
	}))
	defer server.Close()

	var output bytes.Buffer
	cmd := newReputationCmd(&Options{ServerURL: server.URL, Output: outputJSON, Timeout: time.Second})
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"sync", "23"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute reputation sync: %v", err)
	}

	req := <-requests
	if req.Header.Get("Authorization") != "Bearer "+token {
		t.Fatal("reputation sync did not include the configured operator credential")
	}
	if req.Method != http.MethodPost || req.URL.Path != "/api/v1/escrows/23/sync-reputation" {
		t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
	}
	var response map[string]any
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatalf("decode response output: %v\n%s", err, output.String())
	}
	if response["tx_hash"] != "0xabc" {
		t.Fatalf("unexpected response output: %v", response)
	}
}
