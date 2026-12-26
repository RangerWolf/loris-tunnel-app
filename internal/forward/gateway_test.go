package forward

import (
	"context"

	"fmt"

	"net"

	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"loris-tunnel/internal/model"
	"loris-tunnel/internal/testssh"
)

func TestGatewaySSHChain(t *testing.T) {
	target := startAccessSSHFixture(t, "final")
	first := startAccessSSHFixture(t, "first")
	second := startAccessSSHFixture(t, "second")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	chain := []model.Jumper{first, second, target}
	client, closeChain, err := DialSSHChainContext(ctx, chain, func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if key == nil {
			return fmt.Errorf("missing target key")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeChain()
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := session.Output("uptime"); err != nil || string(out) != "final" {
		t.Fatalf("target session returned %q: %v", out, err)
	}

	cancel()
}

func startAccessSSHFixture(t *testing.T, identity string) model.Jumper {
	return testssh.Start(t, identity, func(string) string { return identity })
}
