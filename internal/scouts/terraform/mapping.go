package terraform

import (
	"strings"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// Fact kinds. They are the same kinds the AWS scout uses so AWS checks run
// unchanged over Terraform-derived facts.
const (
	kindRDSInstance  = "rds.db_instance"
	kindRDSCluster   = "rds.db_cluster"
	kindS3Bucket     = "s3.bucket"
	kindASG          = "ec2.autoscaling_group"
	kindElastiCache  = "elasticache.replication_group"
	kindNATGateway   = "ec2.nat_gateway"
	keyTerraformSrc  = "tf.source"
	sourcePrefix     = "terraform:"
	typeS3Bucket     = "aws_s3_bucket"
	typeS3Versioning = "aws_s3_bucket_versioning"
	typeS3PAB        = "aws_s3_bucket_public_access_block"
	typeS3Lifecycle  = "aws_s3_bucket_lifecycle_configuration"
)

// keyValue is one fact before it is stamped with time and source.
type keyValue struct {
	key   string
	value any
}

// observation is everything one resource contributes.
type observation struct {
	ref    contracts.ResourceRef
	source string
	facts  []keyValue
}

// mapper turns one resource into facts. It returns the kind of the resource.
type mapper func(c *mapCtx, r *resource, b *builder) (kind string)

// builder collects facts and drops any whose inputs are unknown until apply.
type builder struct{ facts []keyValue }

// put records a fact unless unknown is true: an unknown value is no evidence.
func (b *builder) put(key string, value any, unknown bool) {
	if unknown {
		return
	}
	b.facts = append(b.facts, keyValue{key, value})
}

// mapCtx is the per-document lookup state shared by mappers.
type mapCtx struct {
	doc     *document
	buckets map[string]*bucketParts // bucket address -> joined sub-resources
}

// bucketParts are the separate resources that configure a bucket.
type bucketParts struct{ versioning, pab, lifecycle *resource }

var mappers = map[string]mapper{
	"aws_db_instance":                   mapDBInstance,
	"aws_rds_cluster":                   mapRDSCluster,
	typeS3Bucket:                        mapBucket,
	"aws_autoscaling_group":             mapASG,
	"aws_elasticache_replication_group": mapElastiCache,
	"aws_nat_gateway":                   mapNATGateway,
}

// observations maps every supported resource in d. file is recorded in the
// tf.source fact.
func (d *document) observations(file string) []observation {
	c := &mapCtx{doc: d, buckets: joinBuckets(d)}
	var out []observation
	for i := range d.resources {
		r := &d.resources[i]
		m, ok := mappers[r.Type]
		if !ok {
			continue
		}
		var b builder
		kind := m(c, r, &b)
		b.facts = append(b.facts, keyValue{keyTerraformSrc, sourceHint(d.kind, file, r)})
		tags := r.tags()
		out = append(out, observation{
			ref:    contracts.ResourceRef{Provider: contracts.ProviderTerraform, Kind: kind, ID: r.Address, Environment: tags[envTag], Tags: tags},
			source: sourcePrefix + d.kind + ":" + r.Type,
			facts:  b.facts,
		})
	}
	return out
}

// envTag is the resource tag that names an environment, as in the AWS scout.
// Terraform resources carry no account to map, so the tag is all there is.
const envTag = "env"

// sourceHint is the tf.source value. terraform show -json carries no line
// numbers, so the hint is the file plus the resource's address and module.
func sourceHint(docKind, file string, r *resource) map[string]any {
	h := map[string]any{"file": file, "document": docKind, "address": r.Address, "type": r.Type}
	if r.Module != "" {
		h["module"] = r.Module
	}
	if len(r.Actions) > 0 {
		h["actions"] = r.Actions
	}
	return h
}

// joinBuckets attaches versioning, public-access-block and lifecycle
// resources to their bucket, by bucket name or by configuration reference.
func joinBuckets(d *document) map[string]*bucketParts {
	byName := map[string]string{}
	parts := map[string]*bucketParts{}
	for i := range d.resources {
		r := &d.resources[i]
		if r.Type != typeS3Bucket {
			continue
		}
		parts[r.Address] = &bucketParts{}
		for _, attr := range []string{"bucket", "id"} {
			if name := r.str(attr); name != "" {
				if _, taken := byName[name]; !taken {
					byName[name] = r.Address
				}
			}
		}
	}
	for i := range d.resources {
		r := &d.resources[i]
		slot := joinSlot(r.Type)
		if slot == nil {
			continue
		}
		addr, ok := byName[r.str("bucket")]
		if !ok {
			addr, ok = bucketByRef(d.refs[r.Address], parts)
		}
		if !ok {
			continue
		}
		if p := parts[addr]; *slot(p) == nil {
			*slot(p) = r
		}
	}
	return parts
}

// joinSlot returns the accessor for the part a joined resource type fills.
func joinSlot(typ string) func(*bucketParts) **resource {
	if typ == typeS3Versioning {
		return func(p *bucketParts) **resource { return &p.versioning }
	}
	if typ == typeS3PAB {
		return func(p *bucketParts) **resource { return &p.pab }
	}
	if typ == typeS3Lifecycle {
		return func(p *bucketParts) **resource { return &p.lifecycle }
	}
	return nil
}

// bucketByRef finds the bucket a resource references, in sorted order so the
// result never depends on map iteration.
func bucketByRef(refs []string, buckets map[string]*bucketParts) (string, bool) {
	for _, ref := range refs {
		for _, addr := range sortedKeys(buckets) {
			if ref == addr || strings.HasPrefix(ref, addr+".") {
				return addr, true
			}
		}
	}
	return "", false
}
