package gateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
)

type JumperOption struct {
	ID      int    `json:"id"`
	SyncID  string `json:"syncId"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

var hostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$`)

func validTarget(host string, port int) bool {
	if port < 1 || port > 65535 || len(host) > 253 {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	if strings.Trim(host, "0123456789.") == "" || !hostnamePattern.MatchString(host) {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

func (s *Service) resolveDirectStructure(cfg *conf.Config, r Resource) (model.Tunnel, []model.Jumper, error) {
	dynamic := isDynamicSSH(r)
	target := model.Tunnel{RemoteHost: r.TargetHost, RemotePort: r.TargetPort}
	if dynamic {
		target.RemoteHost = ""
		if r.TunnelID != 0 || r.TunnelRef != "" || r.TargetHost != "" || r.TargetPort < 1 || r.TargetPort > 65535 || len(r.JumperRefs) == 0 {
			return target, nil, errors.New("invalid independent connection")
		}
		if r.AuthType != "ssh_key" && r.AuthType != "ssh_agent" {
			return target, nil, errors.New("invalid SSH authentication")
		}
		if err := validateDynamicScope(r); err != nil {
			return target, nil, err
		}
	} else if r.TunnelID != 0 || r.TunnelRef != "" || !validTarget(r.TargetHost, r.TargetPort) || len(r.JumperRefs) == 0 {
		return target, nil, errors.New("invalid independent connection")
	}
	chain := make([]model.Jumper, 0, len(r.JumperRefs))
	seen := map[string]bool{}
	for _, ref := range r.JumperRefs {
		if ref == "" || seen[ref] {
			return target, nil, errors.New("duplicate or empty jumper reference")
		}
		seen[ref] = true
		var selected model.Jumper
		count := 0
		for _, j := range cfg.Jumpers {
			if j.SyncID == ref {
				selected = j
				count++
			}
		}
		if count != 1 || selected.NeedsCredentials {
			return target, nil, errors.New("SSH jumper missing, ambiguous or requires credentials")
		}
		chain = append(chain, selected)
	}
	return target, chain, nil
}

func (s *Service) resolveDirect(cfg *conf.Config, r Resource) (model.Tunnel, []model.Jumper, string, error) {
	target, chain, err := s.resolveDirectStructure(cfg, r)
	if err != nil {
		return target, nil, "", err
	}
	key, err := s.vault.Get(s.credentialKey("fingerprint"))
	if err != nil || key == "" {
		return target, chain, "", nil
	}
	r.Fingerprint = ""
	r.SSHHostKey = ""
	r.SSHTargetHostKeys = nil
	r.Enabled = false
	r.Name = ""
	r.PolicyID = ""
	r.TimeoutSeconds = 0
	r.MaxRows = 0
	// Include fields omitted from JSON explicitly, including the current vault credential.
	secret := ""
	if r.CredentialRef != "" {
		secret, err = s.vault.Get(s.credentialKey(r.CredentialRef))
		if err != nil {
			return target, chain, "", nil
		}
	}
	identity := slices.Clone(chain)
	for i := range identity {
		identity[i].Name = ""
		identity[i].ID = 0
		identity[i].Notes = ""
	}
	raw, err := json.Marshal(struct {
		Resource              Resource
		Chain                 []model.Jumper
		CredentialRef, Secret string
	}{r, identity, r.CredentialRef, secret})
	if err != nil {
		return target, chain, "", err
	}
	mac := hmac.New(sha256.New, []byte(key))
	domain := "direct-v1\x00"
	if isDynamicSSH(r) {
		// Dynamic fingerprints bind the access configuration only; each target
		// host is verified independently at execution time.
		domain = "dynamic-v1\x00"
	}
	mac.Write([]byte(domain))
	mac.Write(raw)
	return target, chain, hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *Service) prepareDirect(cfg *conf.Config, r *Resource, ids []int) (*conf.Config, error) {
	r.TargetHost = strings.TrimSpace(r.TargetHost)
	if isDynamicSSH(*r) {
		if r.TunnelID != 0 || r.TunnelRef != "" || r.TargetHost != "" || r.TargetPort < 1 || r.TargetPort > 65535 {
			return cfg, errors.New("invalid independent connection")
		}
	} else if r.TunnelID != 0 || r.TunnelRef != "" || !validTarget(r.TargetHost, r.TargetPort) {
		return cfg, errors.New("invalid independent connection")
	}
	if len(ids) == 0 {
		_, _, err := s.resolveDirectStructure(cfg, *r)
		return cfg, err
	}
	selected, err := selectJumpers(cfg, ids, r.JumperRefs)
	if err != nil {
		return cfg, err
	}
	refs := make([]string, len(selected))
	needsUpdate := false
	for i, j := range selected {
		refs[i] = j.SyncID
		if refs[i] == "" {
			refs[i] = uuid.NewString()
			needsUpdate = true
		}
	}
	if needsUpdate {
		updated, err := s.storage.Update(func(c *conf.Config) error {
			for i, j := range selected {
				count := 0
				for k, current := range c.Jumpers {
					if current.ID == j.ID && reflect.DeepEqual(current, j) {
						c.Jumpers[k].SyncID = refs[i]
						count++
					}
				}
				if count != 1 {
					return errors.New("jumper changed; select again")
				}
			}
			return nil
		})
		if err != nil {
			return cfg, err
		}
		cfg = updated
	}
	r.JumperRefs = refs
	_, _, err = s.resolveDirectStructure(cfg, *r)
	return cfg, err
}

func sameCredentialContext(a, b Resource) bool {
	return a.Type == b.Type && a.TargetMode == b.TargetMode && a.SSHTargetMode == b.SSHTargetMode && a.TargetHost == b.TargetHost && a.TargetPort == b.TargetPort && a.TunnelRef == b.TunnelRef && a.TunnelID == b.TunnelID && slices.Equal(a.JumperRefs, b.JumperRefs) && a.Username == b.Username && a.AuthType == b.AuthType && a.BypassHostVerification == b.BypassHostVerification && a.KeyPath == b.KeyPath && canonicalKeySource(a.KeySource) == canonicalKeySource(b.KeySource) && a.Database == b.Database && a.TLS == b.TLS && a.CLIPath == b.CLIPath
}

func (s *Service) CheckJumperDeletion(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.storage.Load()
	if err != nil {
		return err
	}
	for _, j := range cfg.Jumpers {
		if j.ID != id || j.SyncID == "" {
			continue
		}
		for _, r := range s.data.Resources {
			if slices.Contains(r.JumperRefs, j.SyncID) {
				return fmt.Errorf("jumper is referenced by gateway connection %s", r.Name)
			}
		}
	}
	return nil
}

func selectJumpers(cfg *conf.Config, ids []int, refs []string) ([]model.Jumper, error) {
	selected := make([]model.Jumper, 0, len(ids))
	seen := map[int]bool{}
	for _, id := range ids {
		if seen[id] {
			return nil, errors.New("duplicate jumper")
		}
		seen[id] = true
		count := 0
		var j model.Jumper
		for _, candidate := range cfg.Jumpers {
			if candidate.ID == id {
				j = candidate
				count++
			}
		}
		if count != 1 || j.NeedsCredentials {
			return nil, errors.New("invalid jumper")
		}
		if j.SyncID != "" {
			for _, other := range cfg.Jumpers {
				if other.ID != j.ID && other.SyncID == j.SyncID {
					return nil, errors.New("jumper identity changed")
				}
			}
		}
		selected = append(selected, j)
	}
	if len(refs) > 0 {
		if len(refs) != len(selected) {
			return nil, errors.New("jumper selection changed")
		}
		for i, j := range selected {
			if refs[i] != j.SyncID {
				return nil, errors.New("jumper identity changed")
			}
		}
	}
	return selected, nil
}

// A saved password must not follow an edited tunnel or a repointed jumper.
// Only public routing information is hashed here. Authentication material
// belongs in the keyed verification fingerprint.
func credentialRoute(target model.Tunnel, chain []model.Jumper) string {
	type hop struct {
		Ref, Host, User string
		Port            int
	}
	route := []hop{}
	for _, j := range chain {
		route = append(route, hop{j.SyncID, j.Host, j.User, j.Port})
	}
	raw, _ := json.Marshal([]any{target.RemoteHost, target.RemotePort, route})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}
