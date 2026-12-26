package gateway

import (
	"context"
	"strings"
	"testing"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
	"loris-tunnel/internal/testssh"
)

func TestDeleteResourceClearsTunnelReferenceAndMCPVisibility(t *testing.T) {
	s, v, _ := testService(t)
	jump := testssh.Start(t, "jump", func(command string) string {
		if strings.Contains(command, "--version") {
			return "mysql  Ver 8.0.39"
		}
		if strings.Contains(command, "--host=db.internal") {
			return "one\n1\n"
		}
		return ""
	})
	jump.ID = 1
	jump.Name = "prod-jump"
	_, err := s.storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{jump}
		c.Tunnels = []model.Tunnel{
			{ID: 1, Name: "prod-mysql", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "db.internal", RemotePort: 3306, JumperIDs: []int{1}},
			{ID: 2, Name: "reporting-mysql", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "db.internal", RemotePort: 3306, JumperIDs: []int{1}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	create := func(name string, tunnelID int) ResourceView {
		t.Helper()
		in := ResourceInput{
			Resource: Resource{
				Name:     name,
				Type:     "mysql",
				TunnelID: tunnelID,
				PolicyID: "sql-readonly",
				Username: "reader",
			},
			Password: "db-password",
		}
		proof, err := s.TestDraft(ctx, in)
		if err != nil || proof.VerificationToken == "" {
			t.Fatalf("draft %s failed: %+v %v", name, proof, err)
		}
		in.VerificationToken = proof.VerificationToken
		st, err := s.SaveResource(in)
		if err != nil {
			t.Fatalf("save %s failed: %v", name, err)
		}
		for _, row := range st.Resources {
			if row.Name == name {
				return row
			}
		}
		t.Fatalf("saved resource %s missing", name)
		return ResourceView{}
	}

	first := create("prod-reader", 1)
	second := create("report-reader", 2)
	if _, err = s.SetEnabled(first.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetEnabled(second.ID, true); err != nil {
		t.Fatal(err)
	}

	// Both tunnels are protected while referenced.
	if err = s.CheckTunnelDeletion(1); err == nil {
		t.Fatal("tunnel 1 must be protected while referenced")
	}
	if err = s.CheckTunnelDeletion(2); err == nil {
		t.Fatal("tunnel 2 must be protected while referenced")
	}
	visible, err := s.agentResources()
	if err != nil || len(visible) != 2 {
		t.Fatalf("expected two MCP visible resources, got %+v %v", visible, err)
	}

	// Removing the first association releases only tunnel 1 and revokes access.
	if _, err = s.DeleteResource(first.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckTunnelDeletion(1); err != nil {
		t.Fatalf("tunnel 1 should be deletable after its association was removed: %v", err)
	}
	if err = s.CheckTunnelDeletion(2); err == nil {
		t.Fatal("tunnel 2 must remain protected by its own association")
	}
	visible, err = s.agentResources()
	if err != nil || len(visible) != 1 || visible[0].ID != second.ID {
		t.Fatalf("deleted resource must disappear from MCP while the other remains: %+v %v", visible, err)
	}

	if _, err = s.DeleteResource(second.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckTunnelDeletion(2); err != nil {
		t.Fatalf("tunnel 2 should be deletable after cleanup: %v", err)
	}
	visible, err = s.agentResources()
	if err != nil || len(visible) != 0 {
		t.Fatalf("all deleted resources must be gone from MCP: %+v %v", visible, err)
	}
	for _, secret := range v {
		if secret == "db-password" {
			t.Fatal("credential cleanup must remove deleted resource passwords")
		}
	}
}
