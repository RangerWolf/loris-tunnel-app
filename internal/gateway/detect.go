package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"loris-tunnel/internal/forward"
	"loris-tunnel/internal/model"
	"path"
	"regexp"
	"strings"
	"time"
)

type CLISelection struct {
	Type       string   `json:"type"`
	CLIPath    string   `json:"cliPath"`
	TunnelID   int      `json:"tunnelId"`
	TargetPort int      `json:"targetPort,omitempty"`
	JumperIDs  []int    `json:"jumperIds"`
	JumperRefs []string `json:"jumperRefs"`
	Force      bool     `json:"force,omitempty"`
}

func cliCacheKey(chain []model.Jumper, dbType, cli string) string {
	type hop struct {
		SyncID, Host, User, AuthType, KeyPath string
		Port                                  int
	}
	hops := make([]hop, 0, len(chain))
	for _, j := range chain {
		hops = append(hops, hop{j.SyncID, j.Host, j.User, j.AuthType, j.KeyPath, j.Port})
	}
	raw, _ := json.Marshal(struct {
		Type string
		CLI  string
		Hops []hop
	}{dbType, cli, hops})
	return string(raw)
}

func (s *Service) getCachedCLI(key string) (CLIReport, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	report, ok := s.cliCache[key]
	return report, ok
}

func (s *Service) setCachedCLI(key string, report CLIReport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cliCache == nil {
		s.cliCache = map[string]CLIReport{}
	}
	s.cliCache[key] = report
}

func (s *Service) deleteCachedCLI(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cliCache, key)
}

func (s *Service) invalidateCLICacheForResource(chain []model.Jumper, r Resource, port int) {
	if r.Type == "ssh" || len(chain) == 0 {
		return
	}
	cli, err := databaseCLIForPort(r, port)
	if err != nil {
		return
	}
	s.deleteCachedCLI(cliCacheKey(chain, r.Type, cli))
}
type CLIReport struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

var cliVersion = regexp.MustCompile(`[0-9]{1,4}(\.[0-9]{1,5}){1,3}`)

func (s *Service) DetectCLI(parent context.Context, in CLISelection) (CLIReport, error) {
	var report CLIReport
	cfg, err := s.storage.Load()
	if err != nil {
		return report, err
	}
	var chain []model.Jumper
	port := in.TargetPort
	if in.TunnelID > 0 && len(in.JumperIDs) == 0 {
		var selected model.Tunnel
		count := 0
		for _, t := range cfg.Tunnels {
			if t.ID == in.TunnelID {
				selected = t
				count++
			}
		}
		if count != 1 {
			return report, errors.New("INVALID_TARGET")
		}
		port = selected.RemotePort
		chain, err = resolveTunnelJumpers(cfg, selected)
		if err != nil || len(chain) == 0 {
			return report, errors.New("INVALID_TARGET")
		}
	} else {
		chain, err = selectJumpers(cfg, in.JumperIDs, in.JumperRefs)
		if err != nil || len(chain) == 0 {
			return report, errors.New("INVALID_TARGET")
		}
	}
	name, err := databaseCLIForPort(Resource{Type: in.Type}, port)
	if err != nil {
		return report, err
	}
	cli, err := databaseCLIForPort(Resource{Type: in.Type, CLIPath: strings.TrimSpace(in.CLIPath)}, port)
	if err != nil || (!validDatabaseCLIName(in.Type, cli) && path.Base(cli) != name) {
		return report, errors.New("invalid database CLI path")
	}
	cacheKey := cliCacheKey(chain, in.Type, cli)
	if !in.Force {
		if cached, ok := s.getCachedCLI(cacheKey); ok {
			return cached, nil
		}
	}
	ctx, finish, err := s.beginPreview(parent, "cli", 10*time.Second)
	if err != nil {
		return report, err
	}
	defer finish()
	client, closeChain, err := forward.DialSSHChainContextWithTraffic(ctx, chain, nil, s.traffic)
	if err != nil {
		s.deleteCachedCLI(cacheKey)
		return report, requestError(ctx, "JUMPER_FAILED")
	}
	defer closeChain()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			closeChain()
		case <-done:
		}
	}()
	run := func(args string) (string, error) {
		session, e := client.NewSession()
		if e != nil {
			return "", e
		}
		defer session.Close()
		var out strings.Builder
		limit := outputLimit{remaining: 4096}
		session.Stdout = limit.writer(&out)
		e = session.Run("exec " + shellQuote(cli) + " " + args)
		return out.String(), e
	}
	out, err := run("--version")
	if ctx.Err() != nil {
		s.deleteCachedCLI(cacheKey)
		return report, requestError(ctx, "JUMPER_FAILED")
	}
	if err != nil {
		report.Status = "cliUnknown"
		var exit interface{ ExitStatus() int }
		if errors.As(err, &exit) && exit.ExitStatus() == 127 {
			report.Status = "cliNotInstalled"
		}
		s.deleteCachedCLI(cacheKey)
		return report, nil
	}
	report.Version = cliVersion.FindString(out)
	report.Status = "cliFound"
	s.setCachedCLI(cacheKey, report)
	return report, nil
}
