| ID | Severity | Title | Provider |
|---|---|---|---|
| `aws.acm.expiring` | high | ACM certificate expires within 30 days | aws |
| `aws.asg.ec2_health_only` | medium | Auto Scaling group behind a load balancer ignores its health checks | aws |
| `aws.asg.min_one` | high | Auto Scaling group can shrink to one instance or fewer | aws |
| `aws.asg.single_az` | high | Auto Scaling group uses one Availability Zone | aws |
| `aws.cloudwatch.no_alarm` | high | Resource has no CloudWatch alarm | aws |
| `aws.ebs.no_backup` | medium | EBS volume has no recent snapshot or backup plan | aws |
| `aws.elasticache.no_failover` | medium | ElastiCache has no automatic failover | aws |
| `aws.iam.root_keys` | critical | Root account has access keys | aws |
| `aws.iam.root_no_mfa` | critical | Root account has no MFA | aws |
| `aws.rds.backup_retention` | high | RDS backups kept too briefly | aws |
| `aws.rds.no_deletion_protection` | high | RDS has no deletion protection | aws |
| `aws.rds.no_read_replica` | medium | Production RDS has no read replica | aws |
| `aws.rds.pitr_disabled` | critical | RDS has no point-in-time recovery | aws |
| `aws.rds.restore_untested` | medium | RDS restore not tested in 90 days | aws |
| `aws.rds.single_az` | high | RDS runs in a single Availability Zone | aws |
| `aws.route53.no_health_check` | medium | Route 53 failover or weighted record has no health check | aws |
| `aws.s3.no_lifecycle` | low | S3 bucket has no lifecycle rules | aws |
| `aws.s3.public` | critical | S3 bucket may be publicly accessible | aws |
| `aws.s3.versioning_off` | high | S3 bucket versioning is not enabled | aws |
| `aws.vpc.single_nat` | medium | One NAT gateway serves several Availability Zones | aws |
| `k8s.cert.expiring` | high | Certificate expires within 30 days | k8s |
| `k8s.workload.latest_tag` | low | Container image uses the latest tag | k8s |
| `k8s.workload.no_hpa` | low | Deployment has fixed replicas and no autoscaler | k8s |
| `k8s.workload.no_liveness` | low | Workload has no liveness probe | k8s |
| `k8s.workload.no_pdb` | medium | Replicated workload has no PodDisruptionBudget | k8s |
| `k8s.workload.no_readiness` | medium | Container has no readiness probe | k8s |
| `k8s.workload.no_resources` | medium | Container is missing resource requests or limits | k8s |
| `k8s.workload.single_node` | high | All pods run on one node | k8s |
| `k8s.workload.single_replica` | high | Workload runs a single replica | k8s |
| `k8s.workload.single_zone` | high | All pods run in one zone | k8s |
