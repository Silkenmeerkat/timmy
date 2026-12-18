package memory

import (
	"context"
	"fmt"
)

// StartScan records the start of a scan and returns its id.
func (s *Store) StartScan(ctx context.Context) (int64, error) {
	s.idMu.Lock()
	defer s.idMu.Unlock()
	id, err := nextID(ctx, s.db, "scans")
	if err != nil {
		return 0, fmt.Errorf("memory: start scan: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, s.d.bind(`INSERT INTO scans (id, started_at) VALUES (?, ?)`), id, s.clock.Now().UnixNano()); err != nil {
		return 0, fmt.Errorf("memory: start scan: %w", err)
	}
	return id, nil
}
