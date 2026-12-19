package aws

import (
	"strings"
	"testing"

	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

// A Terraform finding's resource id is an address such as aws_db_instance.main,
// not a name. Snippets must point at that address instead of pretending it is
// the identifier or bucket name.
func TestTerraformFindingsReferenceTheResourceByAddress(t *testing.T) {
	cases := []struct {
		check, kind, addr string
		facts             map[string]any
		tags              map[string]string
		env               string
		intro             string   // first paragraph, unchanged from the AWS form
		want              []string // substrings of the remediation
	}{
		{"aws.rds.backup_retention", "rds.db_instance", "aws_db_instance.main", map[string]any{"backup.retention_days": 1}, nil, "",
			"Raise the backup retention period", []string{"# in aws_db_instance.main\n", "backup_retention_period = 7"}},
		{"aws.rds.pitr_disabled", "rds.db_cluster", "module.data.aws_rds_cluster.ledger", map[string]any{"backup.retention_days": 0}, nil, "",
			"Turn automated backups on", []string{"# in module.data.aws_rds_cluster.ledger\n", "backup_retention_period = 7"}},
		{"aws.rds.no_deletion_protection", "rds.db_instance", "aws_db_instance.main", map[string]any{"deletion_protection": false}, nil, "",
			"Enable deletion protection", []string{"# in aws_db_instance.main\n", "deletion_protection = true"}},
		{"aws.rds.single_az", "rds.db_instance", "aws_db_instance.main", map[string]any{"multi_az": false}, nil, "",
			"Enable Multi-AZ", []string{"# in aws_db_instance.main\n", "multi_az = true"}},
		{"aws.rds.restore_untested", "rds.db_instance", "aws_db_instance.main", map[string]any{"backup.retention_days": 7}, nil, "",
			"Restore the latest snapshot", []string{"# in aws_db_instance.main\n", `"timmy:last-restore-test" = "YYYY-MM-DD"`}},
		{"aws.rds.no_read_replica", "rds.db_instance", "aws_db_instance.main", map[string]any{"read_replicas.count": 0}, nil, "prod",
			"Add a read replica", []string{"replicate_source_db = aws_db_instance.main.identifier\n", `identifier          = "main-replica"`}},
		{"aws.s3.versioning_off", "s3.bucket", "aws_s3_bucket.logs", map[string]any{"versioning.status": "Disabled"}, nil, "",
			"Enable versioning", []string{"bucket = aws_s3_bucket.logs.id\n"}},
		{"aws.s3.no_lifecycle", "s3.bucket", "aws_s3_bucket.logs", map[string]any{"lifecycle.rules_count": 0}, nil, "",
			"Add a lifecycle rule", []string{"bucket = aws_s3_bucket.logs.id\n"}},
		{"aws.s3.public", "s3.bucket", "aws_s3_bucket.logs", map[string]any{"public_access_block.block_public_acls": false}, nil, "",
			"Block all public access", []string{"bucket                  = aws_s3_bucket.logs.id\n"}},
		{"aws.asg.min_one", "ec2.autoscaling_group", "module.web.aws_autoscaling_group.web", map[string]any{"min_size": 1}, nil, "",
			"Raise the minimum", []string{"# in module.web.aws_autoscaling_group.web\n", "min_size = 2"}},
		{"aws.asg.single_az", "ec2.autoscaling_group", "module.web.aws_autoscaling_group.web", map[string]any{"azs": []string{"eu-west-1a"}}, nil, "",
			"Add a second zone", []string{"# in module.web.aws_autoscaling_group.web\n", "vpc_zone_identifier = [aws_subnet.a.id, aws_subnet.b.id]"}},
		{"aws.asg.ec2_health_only", "ec2.autoscaling_group", "module.web.aws_autoscaling_group.web", map[string]any{"health_check_type": "EC2", "load_balancer.attached": true}, nil, "",
			"Use load balancer health checks", []string{"# in module.web.aws_autoscaling_group.web\n", `health_check_type = "ELB"`}},
		{"aws.elasticache.no_failover", "elasticache.replication_group", "module.web.aws_elasticache_replication_group.sessions", map[string]any{"automatic_failover": false}, nil, "",
			"Enable automatic failover", []string{"# in module.web.aws_elasticache_replication_group.sessions\n", "automatic_failover_enabled = true"}},
	}
	for _, c := range cases {
		t.Run(c.check+" "+c.addr, func(t *testing.T) {
			tf := contracts.ResourceRef{Provider: contracts.ProviderTerraform, Kind: c.kind, ID: c.addr, Tags: c.tags, Environment: c.env}
			got := run(t, c.check, facts(t, tf, c.facts)...)
			if len(got) != 1 {
				t.Fatalf("want one finding, got %+v", got)
			}
			fix := got[0].Remediation
			if !strings.HasPrefix(fix, c.intro) {
				t.Errorf("remediation must keep its explanation %q:\n%s", c.intro, fix)
			}
			for _, w := range c.want {
				if !strings.Contains(fix, w) {
					t.Errorf("remediation lacks %q:\n%s", w, fix)
				}
			}
			if strings.Contains(fix, `"`+c.addr+`"`) || strings.Contains(fix, "= "+`"main"`) {
				t.Errorf("the address must not be used as a name:\n%s", fix)
			}

			// The same finding on a real AWS resource keeps real names.
			aws := ref(c.kind, "arn:aws:x:us-east-1:1:thing:orders")
			aws.Tags, aws.Environment = c.tags, c.env
			got = run(t, c.check, facts(t, aws, c.facts)...)
			if len(got) != 1 || strings.Contains(got[0].Remediation, "# in ") {
				t.Fatalf("AWS finding must keep the full snippet, got %+v", got)
			}
		})
	}
}
