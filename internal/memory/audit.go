package memory

// AuditLog is the append-only audit repository. It deliberately exposes no
// update or delete methods; a reflection test pins its method set.
type AuditLog struct{ s *Store }
