# Check examples

## Contents

- Boundary check
- Serious check
- Multi-fact check

## Boundary check

Rule: RDS backup retention below 7 days.

```go
func rdsBackup(facts *contracts.FactIndex) ([]contracts.Finding, error) {
	var out []contracts.Finding
	for _, res := range facts.ByKind("rds.db_instance") {
		fact, ok := facts.Value(res.ID, "backup.retention_days")
		if !ok {
			continue
		}
		days, isInt := fact.Int()
		if !isInt || days >= minRetentionDays {
			continue
		}
		f, err := check.FindingFor(rdsBackupMeta, res, []string{fact.ID},
			fmt.Sprintf("Backups are kept for %d days.", days),
			"A bad deploy found after the window cannot be rolled back from backup.",
			"Set the backup retention period to at least 7 days.", "")
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}
```

Tests: retention 7 passes, 6 fails, 0 fails, a string value yields nothing, no fact yields nothing.

## Serious check

Rule: S3 bucket allows public reads. Set `Serious: true` and `DefaultSeverity: contracts.SeverityCritical`. The Finding `Detail` states the exposure plainly, with no humor, because the persona switches to plain language for serious checks.

## Multi-fact check

Rule: a Deployment with one replica and no PodDisruptionBudget.

1. Read `replicas` and `pdb.present` for the same resource.
2. Skip the resource if either Fact is absent.
3. Cite both Fact ids in `Evidence`, in a stable order.
4. Test the four combinations of the two Facts.
