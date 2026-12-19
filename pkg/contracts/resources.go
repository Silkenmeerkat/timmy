package contracts

// Provider identifies where a resource lives.
type Provider string

// Known providers.
const (
	ProviderAWS       Provider = "aws"
	ProviderK8s       Provider = "k8s"
	ProviderTerraform Provider = "terraform"
)

// Valid reports whether p is a known provider.
func (p Provider) Valid() bool {
	switch p {
	case ProviderAWS, ProviderK8s, ProviderTerraform:
		return true
	}
	return false
}

// ResourceRef identifies one infrastructure resource.
type ResourceRef struct {
	Provider    Provider          `json:"provider"`
	Kind        string            `json:"kind"` // "rds.db_instance", "apps/v1/Deployment"
	ID          string            `json:"id"`   // ARN | "namespace/name" | Terraform address
	Region      string            `json:"region,omitempty"`
	Account     string            `json:"account,omitempty"`
	Environment string            `json:"environment,omitempty"` // from tag/label "env" or config mapping
	Tags        map[string]string `json:"tags,omitempty"`
}

// Key is the resource's identity: provider, account (or kube context), kind and
// id. A Service named like its Deployment, or one name in two kube contexts, are
// different resources. Region, environment and tags describe a resource and are
// not part of its identity.
func (r ResourceRef) Key() string { return stableID(string(r.Provider), r.Account, r.Kind, r.ID) }

// Validate checks the provider is known and kind and id are set.
func (r ResourceRef) Validate() error {
	const typ = "resource_ref"
	if !r.Provider.Valid() {
		return invalid(typ, "provider", "unknown provider %q (want aws, k8s or terraform)", r.Provider)
	}
	if blank(r.Kind) {
		return invalid(typ, "kind", "must not be empty")
	}
	if blank(r.ID) {
		return invalid(typ, "id", "must not be empty")
	}
	return nil
}
