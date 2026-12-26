package gateway

import (
	"context"
	"testing"
)

func TestGatewayTrafficSnapshotCountsSSHAndDatabase(t *testing.T) {
	s, _, in := independentFixture(t)
	ctx := context.Background()

	result, err := s.TestDraft(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	in.VerificationToken = result.VerificationToken
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	resource := state.Resources[0]
	if _, err = s.SetEnabled(resource.ID, true); err != nil {
		t.Fatal(err)
	}

	beforeUp, beforeDown := s.TrafficSnapshot()
	if beforeUp == 0 || beforeDown == 0 {
		t.Fatalf("verification traffic missing: up=%d down=%d", beforeUp, beforeDown)
	}

	if _, err = s.runSSH(ctx, resource.ID, "uptime", false); err != nil {
		t.Fatal(err)
	}
	afterUp, afterDown := s.TrafficSnapshot()
	if afterUp <= beforeUp || afterDown <= beforeDown {
		t.Fatalf("SSH traffic did not increase: before=(%d,%d) after=(%d,%d)", beforeUp, beforeDown, afterUp, afterDown)
	}

	if _, err = s.runSSH(ctx, resource.ID, "not-approved", false); err == nil {
		t.Fatal("policy ignored")
	}
	deniedUp, deniedDown := s.TrafficSnapshot()
	if deniedUp != afterUp || deniedDown != afterDown {
		t.Fatalf("denied command changed traffic: before=(%d,%d) after=(%d,%d)", afterUp, afterDown, deniedUp, deniedDown)
	}

	report, err := s.DetectCLI(ctx, CLISelection{Type: "mysql", JumperIDs: []int{1}})
	if err != nil || report.Status != "cliFound" {
		t.Fatalf("detect: %+v %v", report, err)
	}
	detectUp, detectDown := s.TrafficSnapshot()
	if detectUp <= deniedUp || detectDown <= deniedDown {
		t.Fatalf("CLI detection traffic did not increase: before=(%d,%d) after=(%d,%d)", deniedUp, deniedDown, detectUp, detectDown)
	}

	dbIn := in
	dbIn.ID = ""
	dbIn.Type = "mysql"
	dbIn.PolicyID = "sql-readonly"
	dbIn.TargetHost = "db.example"
	dbIn.TargetPort = 3306
	dbIn.AuthType = ""
	dbIn.Password = "db-secret"
	dbIn.VerificationToken = ""
	if _, err = s.TestDraft(ctx, dbIn); err != nil {
		t.Fatal(err)
	}
	draftUp, draftDown := s.TrafficSnapshot()
	if draftUp <= detectUp || draftDown <= detectDown {
		t.Fatalf("database draft traffic did not increase: before=(%d,%d) after=(%d,%d)", detectUp, detectDown, draftUp, draftDown)
	}

	var empty *Service
	if up, down := empty.TrafficSnapshot(); up != 0 || down != 0 {
		t.Fatalf("nil service snapshot = (%d,%d), want (0,0)", up, down)
	}
}
