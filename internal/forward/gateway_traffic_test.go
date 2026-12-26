package forward

import (
	"context"
	"testing"
	"time"

	"loris-tunnel/internal/model"
)

func TestGatewaySSHChainTrafficCounter(t *testing.T) {
	target := startAccessSSHFixture(t, "final")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	counter := &TrafficCounter{}
	client, closeChain, err := DialSSHChainContextWithTraffic(ctx, []model.Jumper{target}, nil, counter)
	if err != nil {
		t.Fatal(err)
	}
	defer closeChain()

	beforeUp, beforeDown := counter.Snapshot()
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := session.Output("uptime"); err != nil || string(out) != "final" {
		t.Fatalf("target session returned %q: %v", out, err)
	}
	up, down := counter.Snapshot()
	if up <= beforeUp || down <= beforeDown {
		t.Fatalf("traffic did not increase: before=(%d,%d) after=(%d,%d)", beforeUp, beforeDown, up, down)
	}

	var nilCounter *TrafficCounter
	if up, down := nilCounter.Snapshot(); up != 0 || down != 0 {
		t.Fatalf("nil counter snapshot = (%d,%d), want (0,0)", up, down)
	}
}
