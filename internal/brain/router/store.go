package router

import (
	"io"
	"sync"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// OutcomeStore is what the router needs from persistence. WP-N provides the
// durable implementation; MemoryStore is the in-memory one.
type OutcomeStore interface {
	// Record appends an outcome.
	Record(contracts.Outcome) error
	// Recent returns up to n of the newest outcomes for (job, model),
	// oldest first.
	Recent(job contracts.JobType, model string, n int) ([]contracts.Outcome, error)
}

type storeKey struct {
	job   contracts.JobType
	model string
}

// MemoryStore is a goroutine-safe in-memory OutcomeStore.
type MemoryStore struct {
	mu   sync.Mutex
	data map[storeKey][]contracts.Outcome
}

// NewMemoryStore returns an empty store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{data: map[storeKey][]contracts.Outcome{}}
}

// Record validates and appends o.
func (s *MemoryStore) Record(o contracts.Outcome) error {
	if err := o.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := storeKey{o.Job, o.Model}
	s.data[k] = append(s.data[k], o)
	return nil
}

// Recent returns a copy of the newest n outcomes, oldest first.
func (s *MemoryStore) Recent(job contracts.JobType, model string, n int) ([]contracts.Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.data[storeKey{job, model}]
	if n <= 0 {
		return nil, nil
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return append([]contracts.Outcome(nil), all...), nil
}

// LoadOutcomes reads outcomes from JSONL (one contracts.Outcome per line,
// blank lines ignored) and validates each.
func LoadOutcomes(r io.Reader) ([]contracts.Outcome, error) {
	var out []contracts.Outcome
	err := decodeLines(r, func(o contracts.Outcome) error {
		if err := o.Validate(); err != nil {
			return err
		}
		out = append(out, o)
		return nil
	})
	return out, err
}

// LoadOutcomesFile is LoadOutcomes on a file path.
func LoadOutcomesFile(path string) ([]contracts.Outcome, error) {
	return readFile(path, LoadOutcomes)
}
