package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/eddiefleurent/agent-escrow/go-server/internal/authz"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/chain"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/config"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/storage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSyncReputationUsesServerTransportAuthority(t *testing.T) {
	for _, operator := range []bool{false, true} {
		t.Run(map[bool]string{false: "untrusted", true: "operator stdio"}[operator], func(t *testing.T) {
			db, err := storage.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			task, err := db.CreateTask(ctx, "Sync test", "", "0xabc")
			if err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{ChainID: 84532, FactoryAddress: "0x0000000000000000000000000000000000000001"}
			_, err = db.CreateEscrow(ctx, &storage.Escrow{TaskID: task.ID, ChainID: cfg.ChainID,
				FactoryAddress: cfg.FactoryAddress, EscrowAddress: "0x1111111111111111111111111111111111111111", EscrowID: 17, Status: "settled"})
			if err != nil {
				t.Fatal(err)
			}
			mock := chain.NewMockClient()
			s := &Server{db: db, chain: mock, cfg: cfg}
			server := mcp.NewServer(&mcp.Implementation{Name: "sync-test"}, nil)
			s.registerTools(server)
			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			serverCtx := ctx
			if operator {
				serverCtx = authz.WithOperator(ctx)
			}
			finished := make(chan error, 1)
			go func() { finished <- server.Run(serverCtx, serverTransport) }()
			defer func() { cancel(); <-finished }()
			client := mcp.NewClient(&mcp.Implementation{Name: "sync-client"}, nil)
			session, err := client.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "sync_reputation", Arguments: map[string]any{"escrow_id": "1"}})
			if err != nil {
				t.Fatal(err)
			}
			content, ok := result.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("unexpected result: %+v", result)
			}
			if operator {
				if !strings.Contains(content.Text, `"tx_hash"`) || len(mock.SentTxs) != 1 {
					t.Fatalf("transport authority was not propagated: %s", content.Text)
				}
			} else if !strings.Contains(content.Text, authz.ErrNotAuthenticated.Error()) || len(mock.SentTxs) != 0 {
				t.Fatalf("untrusted transport sponsored sync: %s", content.Text)
			}
		})
	}
}
