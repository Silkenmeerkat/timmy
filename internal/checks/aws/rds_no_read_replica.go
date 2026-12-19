package aws

import (
	"fmt"
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

var rdsNoReadReplicaMeta = contracts.CheckMeta{
	ID:              "aws.rds.no_read_replica",
	Title:           "Production RDS has no read replica",
	Provider:        "aws",
	ResourceKinds:   rdsKinds(),
	DefaultSeverity: contracts.SeverityMedium,
	Tags:            []string{"availability", "scaling"},
	Docs:            "A production database with no read replica has nowhere to offload reads and no replica to promote when the primary is lost. Add at least one replica.",
}

func init() { register(rdsNoReadReplicaMeta, "rds.failover", rdsNoReadReplica) }

// isProd reports whether an environment name denotes production. The name is
// resolved by the scout from the config's account mapping, falling back to the
// resource's env tag.
func isProd(env string) bool {
	return strings.EqualFold(env, "prod") || strings.EqualFold(env, "production")
}

func rdsNoReadReplica(ix *contracts.FactIndex, res contracts.ResourceRef) (hit, bool) {
	if !isProd(res.Environment) {
		return hit{}, false
	}
	f, n, ok := intOf(ix, res, "read_replicas.count")
	if !ok || n != 0 {
		return hit{}, false
	}
	return hit{
		evidence: []string{f.ID},
		detail:   fmt.Sprintf("%s runs in the %s environment with no read replicas.", shortName(res.ID), res.Environment),
		blast:    "All reads hit the primary, and losing the primary leaves no replica to promote.",
		remediation: fmt.Sprintf("Add a read replica:\n\nresource \"aws_db_instance\" \"replica\" {\n  identifier          = \"%s-replica\"\n  replicate_source_db = %q\n  instance_class      = \"db.t3.medium\"\n}",
			shortName(res.ID), shortName(res.ID)),
		terraform: fmt.Sprintf("resource \"aws_db_instance\" \"replica\" {\n  identifier          = \"%s-replica\"\n  replicate_source_db = %s.identifier\n  instance_class      = \"db.t3.medium\"\n}",
			res.ID[strings.LastIndex(res.ID, ".")+1:], res.ID),
	}, true
}
