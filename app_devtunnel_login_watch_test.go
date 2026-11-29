package main

import (
	"testing"
	"time"
)

func TestDevTunnelLoginDue(t *testing.T) {
	start := time.Now()
	if !devTunnelLoginDue(start.Add(time.Minute), start, start, devTunnelActiveLoginCheckInterval) {
		t.Fatal("missed the active tunnel check")
	}
	if devTunnelLoginDue(start.Add(30*time.Minute), start.Add(29*time.Minute), start, time.Hour) {
		t.Fatal("checked before an hour")
	}
	if !devTunnelLoginDue(start.Add(time.Hour), start.Add(59*time.Minute), start, time.Hour) {
		t.Fatal("missed the hourly check")
	}
	if !devTunnelLoginDue(start.Add(10*time.Minute), start, start, time.Hour) {
		t.Fatal("missed the wake check")
	}
	if devTunnelLoginDue(start.Add(time.Minute), start, start, 5*time.Minute) {
		t.Fatal("retried a network failure too soon")
	}
}

func TestDevTunnelLoginDetailIsNetwork(t *testing.T) {
	if !devTunnelLoginDetailIsNetwork("dial tcp: i/o timeout") {
		t.Fatal("timeout was treated as an account result")
	}
	if devTunnelLoginDetailIsNetwork("Login token expired") {
		t.Fatal("expired login was treated as a network error")
	}
}
