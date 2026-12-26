package gateway

// TrafficSnapshot returns cumulative bytes sent and received by gateway SSH
// connections, covering SSH command execution, database CLI queries, and
// connection verification.
func (s *Service) TrafficSnapshot() (up, down uint64) {
	if s == nil {
		return 0, 0
	}
	return s.traffic.Snapshot()
}
