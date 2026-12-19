package aws

// FactKeys lists, per resource kind, every Fact key the scout emits. The AWS
// check pack (WP-E) and the Terraform scout's parity test (WP-C) depend on it;
// test/fixtures/aws/fact_keys.json mirrors it and a test keeps them in sync.
var FactKeys = map[string][]string{
	"rds.db_instance":               rdsKeys,
	"rds.db_cluster":                rdsKeys,
	"s3.bucket":                     {"versioning.status", "public_access_block.block_public_acls", "public_access_block.block_public_policy", "public_access_block.ignore_public_acls", "public_access_block.restrict_public_buckets", "lifecycle.rules_count", "encryption.enabled", "object_lock.enabled"},
	"s3.account":                    {"public_access_block.block_public_acls", "public_access_block.block_public_policy", "public_access_block.ignore_public_acls", "public_access_block.restrict_public_buckets"},
	"ec2.autoscaling_group":         {"min_size", "max_size", "desired", "azs", "health_check_type", "load_balancer.attached", "alarms.count"},
	"ec2.instance":                  {"availability_zone"},
	"ebs.volume":                    {"attached", "snapshot.latest_at", "backup.covered"},
	"elasticache.replication_group": {"num_nodes", "automatic_failover", "multi_az", "alarms.count"},
	"ec2.nat_gateway":               {"vpc_id", "subnet_id", "availability_zone", "state", "connectivity_type"},
	"network.vpc":                   {"nat_gateway.count", "nat_gateway.azs", "subnet.azs"},
	"acm.certificate":               {"not_after", "status", "expires_in_days"},
	"route53.record":                {"health_check.attached", "type", "routing_policy"},
	"cloudwatch.dimension":          {"alarms.count", "alarms.names"},
	"iam.account":                   {"root.access_keys_present", "root.mfa_enabled"},
}

var rdsKeys = []string{"engine", "multi_az", "backup.retention_days", "backup.pitr_enabled", "deletion_protection", "read_replicas.count", "storage_encrypted", "latest_restorable_time", "snapshot.latest_at", "alarms.count"}
