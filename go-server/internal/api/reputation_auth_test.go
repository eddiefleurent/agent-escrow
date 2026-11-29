package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSyncReputationRequiresOperatorToken(t *testing.T) {
	for _, configured := range []string{"", strings.Repeat("a", 32)} {
		for _, header := range []string{"", "Bearer wrong-token", "Basic " + configured} {
			env := setup(t)
			env.cfg.AdminToken = configured
			env.mux = NewRouter(env.db, env.mock, env.idx, env.cfg, nil)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/escrows/999/sync-reputation", http.NoBody)
			req.Header.Set("Authorization", header)
			rr := httptest.NewRecorder()
			env.mux.ServeHTTP(rr, req)
			if rr.Code != http.StatusUnauthorized || rr.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("expected bearer challenge before escrow lookup, got %d: %s", rr.Code, rr.Body.String())
			}
			if len(env.mock.SentTxs) != 0 {
				t.Fatal("unauthenticated sync sent a transaction")
			}
		}
	}
}
