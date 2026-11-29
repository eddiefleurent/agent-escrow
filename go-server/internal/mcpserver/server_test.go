package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eddiefleurent/agent-escrow/go-server/internal/authz"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/chain"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/config"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/storage"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDecompositionServiceWiring(t *testing.T) {
	t.Parallel()

	db, err := storage.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	s := &Server{db: db}
	svc := s.decompositionService()
	if svc == nil {
		t.Fatal("expected decomposition service")
	} else {
		if svc.DB != db {
			t.Fatal("expected decomposition service to use server DB dependency")
		}
		if svc.Bidding == nil {
			t.Fatal("expected decomposition service to wire bidding dependency")
		}
	}
}

func TestMCPEmergencyToolRegistration(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cfg  config.Config
		want bool
	}{
		{name: "default"},
		{name: "http only", cfg: config.Config{EmergencyEnabled: true}},
		{name: "mcp only", cfg: config.Config{MCPEmergencyEnabled: true}, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			server := mcp.NewServer(&mcp.Implementation{Name: "test server"}, nil)
			s := &Server{cfg: &tc.cfg}
			s.registerTools(server)
			serverSession, err := server.Connect(ctx, serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer serverSession.Close()
			client := mcp.NewClient(&mcp.Implementation{Name: "test client"}, nil)
			session, err := client.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()

			tools, err := session.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			names := make(map[string]bool)
			for _, tool := range tools.Tools {
				names[tool.Name] = true
			}
			for _, name := range []string{
				"list_dct_audit", "emergency_override_dct", "freeze_address",
				"unfreeze_address", "freeze_escrow", "unfreeze_escrow", "emergency_resolve",
				"list_frozen_addresses", "list_emergency_actions",
			} {
				if names[name] != tc.want {
					t.Errorf("%s registered = %t, want %t", name, names[name], tc.want)
				}
			}
			if !names["sync_reputation"] {
				t.Error("sync_reputation tool is not registered")
			}
		})
	}
}

func TestSyncReputationHandlerUsesSharedService(t *testing.T) {
	ctx := authz.WithOperator(t.Context())
	db, err := storage.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	cfg := &config.Config{ChainID: 84532, FactoryAddress: "0x0000000000000000000000000000000000000001"}
	mock := chain.NewMockClient()
	task, err := db.CreateTask(ctx, "Task", "", "0xabc")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	record, err := db.CreateEscrow(ctx, &storage.Escrow{
		TaskID: task.ID, ChainID: cfg.ChainID, FactoryAddress: cfg.FactoryAddress,
		EscrowAddress: "0x1111111111111111111111111111111111111111", EscrowID: 17, Status: "settled",
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}
	s := &Server{db: db, chain: mock, cfg: cfg}

	result, _, err := s.handleSyncReputation(ctx, nil, escrowIDArgs{EscrowID: FlexibleString("1")})
	if err != nil {
		t.Fatalf("handle sync_reputation: %v", err)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(content.Text, `"tx_hash"`) {
		t.Fatalf("unexpected sync_reputation result: %#v", result.Content)
	}
	if mock.LastSyncOutcomeID == nil || mock.LastSyncOutcomeID.Int64() != 17 || record.ID == 17 {
		t.Fatalf("handler did not route the database escrow to on-chain ID 17: local=%d chain=%v", record.ID, mock.LastSyncOutcomeID)
	}

	mock.OutcomeRecordedVal = true
	mock.Receipt = &types.Receipt{Status: types.ReceiptStatusSuccessful}
	result, _, err = s.handleSyncReputation(ctx, nil, escrowIDArgs{EscrowID: FlexibleString("1")})
	if err != nil {
		t.Fatalf("handle already-recorded sync_reputation: %v", err)
	}
	content, ok = result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("unexpected already-recorded result: %#v", result.Content)
	}
	var response map[string]any
	if err := json.Unmarshal([]byte(content.Text), &response); err != nil {
		t.Fatalf("decode already-recorded result: %v", err)
	}
	if response["already_recorded"] != true {
		t.Fatalf("expected already_recorded result, got %s", content.Text)
	}
	if _, ok := response["tx_hash"]; ok {
		t.Fatalf("already-recorded result included a tx hash: %s", content.Text)
	}
	if len(mock.SentTxs) != 1 {
		t.Fatalf("already-recorded MCP request sent a transaction: %+v", mock.SentTxs)
	}
}
