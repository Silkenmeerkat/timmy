package contracts

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestProviderValid(t *testing.T) {
	for _, p := range []Provider{ProviderAWS, ProviderK8s, ProviderTerraform} {
		if !p.Valid() {
			t.Errorf("%q should be valid", p)
		}
	}
	for _, p := range []Provider{"", "gcp", "AWS"} {
		if p.Valid() {
			t.Errorf("%q should be invalid", p)
		}
	}
}

func TestResourceRefValidate(t *testing.T) {
	if err := rdsRef().Validate(); err != nil {
		t.Fatalf("valid ref rejected: %v", err)
	}
	cases := map[string]struct {
		mut   func(*ResourceRef)
		field string
	}{
		"bad provider": {func(r *ResourceRef) { r.Provider = "gcp" }, "provider"},
		"empty kind":   {func(r *ResourceRef) { r.Kind = "" }, "kind"},
		"empty id":     {func(r *ResourceRef) { r.ID = "" }, "id"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := rdsRef()
			tc.mut(&r)
			wantField(t, r.Validate(), "resource_ref", tc.field)
		})
	}
}

func TestResourceRefJSONShape(t *testing.T) {
	r := ResourceRef{Provider: ProviderK8s, Kind: "apps/v1/Deployment", ID: "shop/web"}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	// Optional fields are omitted; field names are snake_case.
	if diff := cmp.Diff(`{"provider":"k8s","kind":"apps/v1/Deployment","id":"shop/web"}`, string(b)); diff != "" {
		t.Fatalf("json mismatch (-want +got):\n%s", diff)
	}
	full, _ := json.Marshal(ResourceRef{Provider: ProviderAWS, Kind: "k", ID: "i", Region: "r", Account: "a", Environment: "prod", Tags: map[string]string{"x": "y"}})
	want := `{"provider":"aws","kind":"k","id":"i","region":"r","account":"a","environment":"prod","tags":{"x":"y"}}`
	if string(full) != want {
		t.Fatalf("got %s want %s", full, want)
	}
}
