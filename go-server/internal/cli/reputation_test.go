package cli

import (
	"bytes"
	"encoding/json"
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

func TestReputationSyncPostsToEscrowEndpoint(t *testing.T) {
	t.Parallel()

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
