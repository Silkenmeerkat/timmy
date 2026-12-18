package k8s

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
)

// Name is the scout's registry name.
const Name = "k8s"

// Clients are the API clients for one kube context.
type Clients struct {
	Context string // name recorded on every ResourceRef (as Account)
	Kube    kubernetes.Interface
	Dynamic dynamic.Interface
}

// Connector builds Clients for a kube context ("" means the default context
// or the in-cluster configuration).
type Connector func(kubeconfig, kubeContext string) (Clients, error)

// Scout collects Facts from one or more Kubernetes clusters.
type Scout struct {
	cfg     config.Config
	clock   contracts.Clock
	audit   audit.Sink
	connect Connector
}

func init() {
	scout.Register(Name, func(cfg config.Config, env scout.Env) (scout.Scout, error) {
		return newScout(cfg, env, defaultConnector), nil
	})
}

func newScout(cfg config.Config, env scout.Env, connect Connector) *Scout {
	return &Scout{cfg: cfg, clock: env.Clock, audit: env.Audit, connect: connect}
}

// Name implements scout.Scout.
func (*Scout) Name() string { return Name }

// Collect implements scout.Scout. A failure in one context or list does not
// stop the others; the failures are joined and returned.
func (s *Scout) Collect(ctx context.Context, emit func(contracts.Fact)) error {
	contexts := s.cfg.Scouts.K8s.Contexts
	if len(contexts) == 0 {
		contexts = []string{""}
	}
	var errs []error
	for _, name := range contexts {
		clients, err := s.connect(s.cfg.Scouts.K8s.Kubeconfig, name)
		if err != nil {
			errs = append(errs, fmt.Errorf("k8s context %q: %w", name, err))
			continue
		}
		c := &cluster{scout: s, clients: clients, emit: emit}
		errs = append(errs, c.collect(ctx))
	}
	return errors.Join(errs...)
}
