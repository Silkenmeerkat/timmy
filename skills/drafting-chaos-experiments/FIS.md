# AWS FIS drafts (engine `aws_fis`)

Read this to know what Timmy renders. You never write the template.

## Contents
- Shape
- Action mapping
- What Timmy fills in and what stays a placeholder

## Shape

Timmy renders a CreateExperimentTemplate body with these keys only: `description`, `targets`, `actions`, `stopConditions`, `roleArn`, `tags`, `experimentOptions`.

- Targets are tag-based (`resourceTags`) when the target carries tags, otherwise listed by ARN (`resourceArns`). `selectionMode` is `COUNT(max_targets)`.
- Stop conditions come from the request's `cloudwatch_alarm` stop conditions (`aws:cloudwatch:alarm`). At least one is required.
- `duration_s` must be at least 60 for FIS.

## Action mapping

| Catalog action | FIS action id | FIS target type |
|---|---|---|
| `ec2.terminate_one` | aws:ec2:terminate-instances | aws:ec2:instance |
| `ec2.az_outage_sim` | aws:ec2:stop-instances (restarted after duration) | aws:ec2:instance |
| `rds.failover` | aws:rds:reboot-db-instances with forceFailover | aws:rds:db |
| `elasticache.failover` | aws:elasticache:replicationgroup-interrupt-az-power | aws:elasticache:replicationgroup |
| `network.blackhole_az` | aws:network:disrupt-connectivity | aws:ec2:subnet |

## Placeholders

`roleArn` ends in `REPLACE_ME_FIS_EXPERIMENT_ROLE`. The stop alarm ARN ends in `REPLACE_ME_STOP_ALARM`. `ec2.az_outage_sim` filters on `REPLACE_ME_AZ`. Keep these in the ExperimentRequest; a human replaces them before anyone runs the draft.
