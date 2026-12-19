package terraform

import "slices"

// engineKey and friends name the shared fact keys. They match the AWS scout
// (see test/fixtures/aws/fact_keys.json).
const (
	keyEngine           = "engine"
	keyMultiAZ          = "multi_az"
	keyRetention        = "backup.retention_days"
	keyPITR             = "backup.pitr_enabled"
	keyDeletionProt     = "deletion_protection"
	keyReplicas         = "read_replicas.count"
	keyEncrypted        = "storage_encrypted"
	keyVersioning       = "versioning.status"
	keyLifecycleRules   = "lifecycle.rules_count"
	keyObjectLock       = "object_lock.enabled"
	keyPABPrefix        = "public_access_block."
	statusEnabled       = "Enabled"
	statusDisabled      = "Disabled"
	defaultHealthCheck  = "EC2"
	defaultConnectivity = "public"
)

// putBackup records retention and the PITR flag derived from it.
func putBackup(b *builder, r *resource) {
	days, _ := r.num("backup_retention_period")
	unknown := r.unk("backup_retention_period")
	b.put(keyRetention, days, unknown)
	b.put(keyPITR, days > 0, unknown)
}

func mapDBInstance(c *mapCtx, r *resource, b *builder) string {
	b.put(keyEngine, r.str("engine"), r.unk("engine") || r.str("engine") == "")
	b.put(keyMultiAZ, r.boolean("multi_az"), r.unk("multi_az"))
	putBackup(b, r)
	b.put(keyDeletionProt, r.boolean("deletion_protection"), r.unk("deletion_protection"))
	b.put(keyReplicas, c.replicasOf(r), false)
	b.put(keyEncrypted, r.boolean("storage_encrypted"), r.unk("storage_encrypted"))
	return kindRDSInstance
}

// replicasOf counts the instances that replicate r, whether they name r by
// identifier, id or ARN.
func (c *mapCtx) replicasOf(r *resource) int {
	ids := map[string]bool{}
	for _, attr := range []string{"identifier", "id", "arn"} {
		if v := r.str(attr); v != "" {
			ids[v] = true
		}
	}
	n := 0
	for i := range c.doc.resources {
		o := &c.doc.resources[i]
		if o.Type == "aws_db_instance" && o != r && ids[o.str("replicate_source_db")] {
			n++
		}
	}
	return n
}

func mapRDSCluster(_ *mapCtx, r *resource, b *builder) string {
	b.put(keyEngine, r.str("engine"), r.unk("engine") || r.str("engine") == "")
	b.put(keyMultiAZ, len(r.list("availability_zones")) >= 2, r.unk("availability_zones"))
	putBackup(b, r)
	b.put(keyDeletionProt, r.boolean("deletion_protection"), r.unk("deletion_protection"))
	b.put(keyEncrypted, r.boolean("storage_encrypted"), r.unk("storage_encrypted"))
	return kindRDSCluster
}

func mapBucket(c *mapCtx, r *resource, b *builder) string {
	p := c.buckets[r.Address]
	b.put(keyVersioning, versioningStatus(r, p.versioning), r.unk("versioning") || p.versioning.unk("versioning_configuration"))
	for _, name := range []string{"block_public_acls", "block_public_policy", "ignore_public_acls", "restrict_public_buckets"} {
		b.put(keyPABPrefix+name, p.pab.boolean(name), p.pab.unk(name))
	}
	b.put(keyLifecycleRules, len(p.lifecycle.list("rule")), p.lifecycle.unk("rule"))
	b.put(keyObjectLock, r.boolean("object_lock_enabled"), r.unk("object_lock_enabled"))
	return kindS3Bucket
}

// versioningStatus prefers the separate versioning resource, then the legacy
// inline block on the bucket, then Disabled.
func versioningStatus(bucket, versioning *resource) string {
	if versioning != nil {
		if s, _ := versioning.firstBlock("versioning_configuration")["status"].(string); s != "" {
			return s
		}
		return statusDisabled
	}
	if enabled, _ := bucket.firstBlock("versioning")["enabled"].(bool); enabled {
		return statusEnabled
	}
	return statusDisabled
}

func mapASG(_ *mapCtx, r *resource, b *builder) string {
	for _, f := range [...]struct{ key, attr string }{{"min_size", "min_size"}, {"max_size", "max_size"}, {"desired", "desired_capacity"}} {
		v, present := r.num(f.attr)
		b.put(f.key, v, r.unk(f.attr) || !present)
	}
	azs := stringList(r.list("availability_zones"))
	slices.Sort(azs)
	// With no availability_zones the spread is defined by subnets, which the
	// state does not resolve: make no claim rather than a wrong one.
	b.put("azs", azs, r.unk("availability_zones") || len(azs) == 0)
	health := r.str("health_check_type")
	if health == "" {
		health = defaultHealthCheck
	}
	b.put("health_check_type", health, r.unk("health_check_type"))
	attached := len(r.list("target_group_arns")) > 0 || len(r.list("load_balancers")) > 0
	// An unknown list may still turn out to hold a target group, so "none" is
	// only a claim when both are known; "some" is a claim either way.
	b.put("load_balancer.attached", attached, !attached && (r.unkAny("target_group_arns") || r.unkAny("load_balancers")))
	return kindASG
}

// stringList keeps the string elements of l.
func stringList(l []any) []string {
	out := []string{}
	for _, v := range l {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func mapElastiCache(_ *mapCtx, r *resource, b *builder) string {
	nodes, ok := elastiCacheNodes(r)
	b.put("num_nodes", nodes, !ok || r.unk("num_cache_clusters") || r.unk("num_node_groups") || r.unk("replicas_per_node_group"))
	b.put("automatic_failover", r.boolean("automatic_failover_enabled"), r.unk("automatic_failover_enabled"))
	b.put(keyMultiAZ, r.boolean("multi_az_enabled"), r.unk("multi_az_enabled"))
	return kindElastiCache
}

// elastiCacheNodes is num_cache_clusters, or node groups times their members
// in cluster mode; ok is false when neither is configured.
func elastiCacheNodes(r *resource) (float64, bool) {
	if n, ok := r.num("num_cache_clusters"); ok {
		return n, true
	}
	groups, hasGroups := r.num("num_node_groups")
	replicas, hasReplicas := r.num("replicas_per_node_group")
	if !hasGroups && !hasReplicas {
		return 0, false
	}
	if !hasGroups {
		groups = 1
	}
	return groups * (1 + replicas), true
}

func mapNATGateway(_ *mapCtx, r *resource, b *builder) string {
	b.put("subnet_id", r.str("subnet_id"), r.unk("subnet_id") || r.str("subnet_id") == "")
	conn := r.str("connectivity_type")
	if conn == "" {
		conn = defaultConnectivity
	}
	b.put("connectivity_type", conn, r.unk("connectivity_type"))
	return kindNATGateway
}
