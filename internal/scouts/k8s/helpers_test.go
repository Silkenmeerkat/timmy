package k8s

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
	"github.com/Silkenmeerkat/timmy/pkg/scout"
	k8sfixtures "github.com/Silkenmeerkat/timmy/test/fixtures/k8s"
)

var fixedNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

var certificateGVR = schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}

// rig is a scout wired to fake clients seeded from a fixture cluster.
type rig struct {
	kube  *fake.Clientset
	dyn   *dynamicfake.FakeDynamicClient
	audit *audit.Recorder
	cfg   config.Config
	clock contracts.Clock
	// contexts the connector was asked for, in order.
	asked []string
}

func newRig(t *testing.T, cluster string) *rig {
	t.Helper()
	set, err := k8sfixtures.Load(cluster)
	if err != nil {
		t.Fatal(err)
	}
	custom := make([]runtime.Object, len(set.Custom))
	for i, c := range set.Custom {
		custom[i] = c
	}
	r := &rig{
		kube:  fake.NewClientset(set.Typed...),
		dyn:   dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{certificateGVR: "CertificateList"}, custom...),
		audit: &audit.Recorder{},
		cfg:   config.Default(),
		clock: contracts.FixedClock(fixedNow),
	}
	r.cfg.Scouts.K8s.Contexts = []string{"kind-test"}
	return r
}

func (r *rig) connector(_, kubeContext string) (Clients, error) {
	r.asked = append(r.asked, kubeContext)
	return Clients{Context: kubeContext, Kube: r.kube, Dynamic: r.dyn}, nil
}

func (r *rig) scout() *Scout {
	return newScout(r.cfg, scout.Env{Clock: r.clock, Audit: r.audit}, r.connector)
}

// collect runs the scout and returns every emitted fact.
func (r *rig) collect() (facts, error) {
	var out facts
	err := r.scout().Collect(context.Background(), func(f contracts.Fact) { out = append(out, f) })
	return out, err
}

func (r *rig) mustCollect(t *testing.T) facts {
	t.Helper()
	out, err := r.collect()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type facts []contracts.Fact

// find returns the fact for resource id and key.
func (fs facts) find(id, key string) (contracts.Fact, bool) {
	for _, f := range fs {
		if f.Resource.ID == id && f.Key == key {
			return f, true
		}
	}
	return contracts.Fact{}, false
}

func (fs facts) ofKind(kind string) []contracts.Fact {
	var out []contracts.Fact
	for _, f := range fs {
		if f.Resource.Kind == kind {
			out = append(out, f)
		}
	}
	return out
}

// jsonValue normalises v the way Fact values are normalised.
func jsonValue(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

type factCase struct {
	kind, id, key string
	want          any
}

// checkFacts asserts each case's fact exists with exactly the wanted value.
func checkFacts(t *testing.T, got facts, cases []factCase) {
	t.Helper()
	for _, c := range cases {
		f, ok := got.find(c.id, c.key)
		if !ok {
			t.Errorf("%s %s: no fact %q", c.kind, c.id, c.key)
			continue
		}
		if f.Resource.Kind != c.kind {
			t.Errorf("%s %s: kind = %q, want %q", c.id, c.key, f.Resource.Kind, c.kind)
		}
		if diff := cmp.Diff(jsonValue(t, c.want), f.Value); diff != "" {
			t.Errorf("%s %s %s mismatch (-want +got):\n%s", c.kind, c.id, c.key, diff)
		}
	}
}

var (
	metaGet    = metav1.GetOptions{}
	metaUpdate = metav1.UpdateOptions{}
)
