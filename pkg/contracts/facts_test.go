package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestFactIDIsStableSHA256Prefix(t *testing.T) {
	r := ResourceRef{Provider: ProviderAWS, Account: "111", Kind: "rds.db_instance", ID: "res-1"}
	sum := sha256.Sum256([]byte("aws\x00111\x00rds.db_instance\x00res-1\x00backup.retention_days"))
	want := hex.EncodeToString(sum[:])[:16]
	if got := FactID(r, "backup.retention_days"); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	// The separator prevents ambiguous concatenations from colliding.
	ab := ResourceRef{Provider: ProviderAWS, Kind: "k", ID: "ab"}
	a := ResourceRef{Provider: ProviderAWS, Kind: "k", ID: "a"}
	if FactID(ab, "c") == FactID(a, "bc") {
		t.Fatal("ids must not collide across the resource/key boundary")
	}
}

func TestNewFact(t *testing.T) {
	f, err := NewFact(rdsRef(), "backup.retention_days", 3, "aws:rds:DescribeDBInstances", t0)
	if err != nil {
		t.Fatal(err)
	}
	if f.ID != FactID(rdsRef(), "backup.retention_days") {
		t.Errorf("id not computed from resource+key: %s", f.ID)
	}
	if f.Key != "backup.retention_days" || f.Source != "aws:rds:DescribeDBInstances" || !f.CollectedAt.Equal(t0) {
		t.Errorf("fields not copied: %+v", f)
	}
	// Values are normalised to their JSON form so accessors behave the same
	// whether a fact was built in memory or decoded from storage.
	if _, isFloat := f.Value.(float64); !isFloat {
		t.Errorf("value should normalise to float64, got %T", f.Value)
	}
}

func TestNewFactNormalisesCollectionTime(t *testing.T) {
	loc := time.FixedZone("x", 3600)
	f, err := NewFact(rdsRef(), "k", true, "s", t0.In(loc))
	if err != nil {
		t.Fatal(err)
	}
	if f.CollectedAt.Location() != time.UTC {
		t.Fatalf("collected_at should be UTC, got %v", f.CollectedAt.Location())
	}
}

func TestNewFactRejects(t *testing.T) {
	bad := rdsRef()
	bad.ID = ""
	cases := map[string]struct {
		build func() (Fact, error)
		field string
	}{
		"invalid resource": {func() (Fact, error) { return NewFact(bad, "k", 1, "s", t0) }, "id"},
		"empty key":        {func() (Fact, error) { return NewFact(rdsRef(), "", 1, "s", t0) }, "key"},
		"empty source":     {func() (Fact, error) { return NewFact(rdsRef(), "k", 1, "", t0) }, "source"},
		"zero time":        {func() (Fact, error) { return NewFact(rdsRef(), "k", 1, "s", time.Time{}) }, "collected_at"},
		"non-json value":   {func() (Fact, error) { return NewFact(rdsRef(), "k", make(chan int), "s", t0) }, "value"},
		"NaN value":        {func() (Fact, error) { return NewFact(rdsRef(), "k", math.NaN(), "s", t0) }, "value"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := tc.build()
			typ := "fact"
			if tc.field == "id" {
				typ = "resource_ref"
			}
			wantField(t, err, typ, tc.field)
		})
	}
}

func mustFact(t *testing.T, r ResourceRef, key string, v any) Fact {
	t.Helper()
	f, err := NewFact(r, key, v, "test", t0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFactAccessors(t *testing.T) {
	r := rdsRef()
	b := mustFact(t, r, "multi_az", true)
	n := mustFact(t, r, "retention", 7)
	fl := mustFact(t, r, "ratio", 0.5)
	s := mustFact(t, r, "engine", "postgres")
	ss := mustFact(t, r, "azs", []string{"a", "b"})
	mixed := mustFact(t, r, "mixed", []any{"a", 1})
	null := mustFact(t, r, "none", nil)

	if v, ok := b.Bool(); !ok || !v {
		t.Errorf("Bool: %v %v", v, ok)
	}
	if _, ok := n.Bool(); ok {
		t.Error("Bool on number should be !ok")
	}
	if v, ok := n.Int(); !ok || v != 7 {
		t.Errorf("Int: %v %v", v, ok)
	}
	if _, ok := fl.Int(); ok {
		t.Error("Int on 0.5 should be !ok")
	}
	if _, ok := s.Int(); ok {
		t.Error("Int on string should be !ok")
	}
	if v, ok := fl.Float(); !ok || v != 0.5 {
		t.Errorf("Float: %v %v", v, ok)
	}
	if _, ok := s.Float(); ok {
		t.Error("Float on string should be !ok")
	}
	if v, ok := s.Str(); !ok || v != "postgres" {
		t.Errorf("Str: %v %v", v, ok)
	}
	if _, ok := n.Str(); ok {
		t.Error("Str on number should be !ok")
	}
	if v, ok := ss.Strings(); !ok || !cmp.Equal(v, []string{"a", "b"}) {
		t.Errorf("Strings: %v %v", v, ok)
	}
	if _, ok := mixed.Strings(); ok {
		t.Error("Strings on mixed list should be !ok")
	}
	if _, ok := s.Strings(); ok {
		t.Error("Strings on scalar should be !ok")
	}
	if !null.IsNull() || s.IsNull() {
		t.Error("IsNull wrong")
	}
}

func TestFactIntRejectsOutOfRange(t *testing.T) {
	f := mustFact(t, rdsRef(), "huge", 1e300)
	if _, ok := f.Int(); ok {
		t.Fatal("Int on 1e300 should be !ok")
	}
}

func TestFactJSONRoundTrip(t *testing.T) {
	f := mustFact(t, rdsRef(), "azs", []string{"a"})
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"id"`, `"resource"`, `"key"`, `"value"`, `"source"`, `"collected_at"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("missing json key %s in %s", k, b)
		}
	}
	var back Fact
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(f, back); diff != "" {
		t.Fatalf("round trip mismatch (-want +got):\n%s", diff)
	}
}

func TestFactIndex(t *testing.T) {
	db := rdsRef()
	other := ResourceRef{Provider: ProviderAWS, Kind: "rds.db_instance", ID: "arn:a-first"}
	bucket := ResourceRef{Provider: ProviderAWS, Kind: "s3.bucket", ID: "arn:bucket"}

	ret := mustFact(t, db, "backup.retention_days", 3)
	az := mustFact(t, db, "multi_az", false)
	o := mustFact(t, other, "multi_az", true)
	bv := mustFact(t, bucket, "versioning", "Suspended")

	ix := NewFactIndex(ret, az)
	ix.Add(o)
	ix.Add(bv)

	if ix.Len() != 4 {
		t.Fatalf("Len = %d", ix.Len())
	}
	if got, ok := ix.Get(ret.ID); !ok || got.ID != ret.ID {
		t.Fatal("Get failed")
	}
	if _, ok := ix.Get("nope"); ok {
		t.Fatal("Get on unknown id should be !ok")
	}
	if got, ok := ix.Value(db, "multi_az"); !ok || got.ID != az.ID {
		t.Fatal("Value lookup failed")
	}
	if _, ok := ix.Value(db, "missing"); ok {
		t.Fatal("Value on missing key should be !ok")
	}

	// ByResource is sorted by key.
	keys := []string{}
	for _, f := range ix.ByResource(db) {
		keys = append(keys, f.Key)
	}
	if diff := cmp.Diff([]string{"backup.retention_days", "multi_az"}, keys); diff != "" {
		t.Fatalf("ByResource keys (-want +got):\n%s", diff)
	}
	if len(ix.ByResource(ResourceRef{Provider: ProviderAWS, Kind: "k", ID: "unknown"})) != 0 {
		t.Fatal("ByResource unknown should be empty")
	}

	// ByKind returns distinct resources sorted by id.
	ids := []string{}
	for _, r := range ix.ByKind("rds.db_instance") {
		ids = append(ids, r.ID)
	}
	if diff := cmp.Diff([]string{"arn:a-first", db.ID}, ids); diff != "" {
		t.Fatalf("ByKind (-want +got):\n%s", diff)
	}

	// All is sorted by fact id.
	all := ix.All()
	for i := 1; i < len(all); i++ {
		if all[i-1].ID > all[i].ID {
			t.Fatal("All not sorted by id")
		}
	}
}

func TestFactIndexReplacesDuplicateID(t *testing.T) {
	db := rdsRef()
	ix := NewFactIndex(mustFact(t, db, "multi_az", false))
	ix.Add(mustFact(t, db, "multi_az", true))
	if ix.Len() != 1 {
		t.Fatalf("duplicate id should replace, Len=%d", ix.Len())
	}
	f, _ := ix.Value(db, "multi_az")
	if v, _ := f.Bool(); !v {
		t.Fatal("later fact should win")
	}
	if len(ix.ByResource(db)) != 1 {
		t.Fatal("ByResource should not duplicate replaced facts")
	}
}

func TestFactIndexConcurrentAdd(t *testing.T) {
	facts := make([]Fact, 50)
	for i := range facts {
		r := ResourceRef{Provider: ProviderK8s, Kind: "apps/v1/Deployment", ID: fmt.Sprintf("ns/w%d", i)}
		facts[i] = mustFact(t, r, "spec.replicas", i)
	}
	ix := NewFactIndex()
	var wg sync.WaitGroup
	for _, f := range facts {
		wg.Go(func() {
			ix.Add(f)
			_ = ix.All() // concurrent readers too
		})
	}
	wg.Wait()
	if ix.Len() != 50 {
		t.Fatalf("Len = %d, want 50", ix.Len())
	}
}

func TestFactIntRangeBoundaries(t *testing.T) {
	// float64 can represent -2^63 exactly (valid int64) and 2^63 (one past MaxInt64).
	minF := mustFact(t, rdsRef(), "min", float64(math.MinInt64))
	if v, ok := minF.Int(); !ok || v != math.MinInt64 {
		t.Errorf("Int(-2^63) = %v %v, want MinInt64 true", v, ok)
	}
	if _, ok := mustFact(t, rdsRef(), "max", math.Exp2(63)).Int(); ok {
		t.Error("Int(2^63) must be !ok: it overflows int64")
	}
	if _, ok := mustFact(t, rdsRef(), "below", -math.Exp2(64)).Int(); ok {
		t.Error("Int(-2^64) must be !ok")
	}
}

// Two resources are the same only if provider, account, kind and id all match:
// a Service named like its Deployment, or one Deployment name in two kube
// contexts, must not overwrite each other.
func TestResourceIdentityIncludesProviderAccountAndKind(t *testing.T) {
	base := ResourceRef{Provider: ProviderK8s, Account: "prod", Kind: "apps/v1/Deployment", ID: "legacy/api"}
	variants := map[string]ResourceRef{
		"kind":     {Provider: ProviderK8s, Account: "prod", Kind: "v1/Service", ID: "legacy/api"},
		"account":  {Provider: ProviderK8s, Account: "staging", Kind: "apps/v1/Deployment", ID: "legacy/api"},
		"provider": {Provider: ProviderTerraform, Account: "prod", Kind: "apps/v1/Deployment", ID: "legacy/api"},
	}
	for name, v := range variants {
		if v.Key() == base.Key() {
			t.Errorf("%s: Key must differ", name)
		}
		if FactID(v, "replicas") == FactID(base, "replicas") {
			t.Errorf("%s: FactID must differ", name)
		}
		if FindingID("c", v) == FindingID("c", base) {
			t.Errorf("%s: FindingID must differ", name)
		}
	}
	tagged := base
	tagged.Region, tagged.Environment, tagged.Tags = "eu-west-1", "prod", map[string]string{"a": "b"}
	if tagged.Key() != base.Key() || FactID(tagged, "k") != FactID(base, "k") {
		t.Error("region, environment and tags describe a resource; they must not change its identity")
	}
}

func TestFactIndexKeepsSameIDOfDifferentKinds(t *testing.T) {
	dep := ResourceRef{Provider: ProviderK8s, Account: "ctx", Kind: "apps/v1/Deployment", ID: "legacy/api"}
	svc := ResourceRef{Provider: ProviderK8s, Account: "ctx", Kind: "v1/Service", ID: "legacy/api"}
	ix := NewFactIndex(mustFact(t, dep, "replicas", 1), mustFact(t, svc, "type", "ClusterIP"))
	if got := ix.ByKind("apps/v1/Deployment"); len(got) != 1 || got[0].Kind != dep.Kind {
		t.Fatalf("Deployment lost behind the Service: %+v", got)
	}
	if got := ix.ByResource(dep); len(got) != 1 || got[0].Key != "replicas" {
		t.Fatalf("ByResource(dep) = %+v", got)
	}
	if _, ok := ix.Value(svc, "replicas"); ok {
		t.Fatal("the Service must not see the Deployment's facts")
	}
}
