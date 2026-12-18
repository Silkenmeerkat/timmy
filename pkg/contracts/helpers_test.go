package contracts

import (
	"errors"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func rdsRef() ResourceRef {
	return ResourceRef{
		Provider: ProviderAWS,
		Kind:     "rds.db_instance",
		ID:       "arn:aws:rds:us-east-1:111111111111:db:orders",
		Region:   "us-east-1",
		Account:  "111111111111",
		Tags:     map[string]string{"env": "prod"},
	}
}

// wantField asserts err is a *ValidationError for the given type and field.
func wantField(t *testing.T, err error, typ, field string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected validation error on %s.%s, got nil", typ, field)
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected *ValidationError, got %T: %v", err, err)
	}
	if ve.Type != typ || ve.Field != field {
		t.Fatalf("expected error on %s.%s, got %s.%s (%v)", typ, field, ve.Type, ve.Field, err)
	}
}

func TestValidationErrorMessage(t *testing.T) {
	err := &ValidationError{Type: "finding", Field: "evidence", Msg: "requires at least one fact id"}
	want := "contracts: finding.evidence: requires at least one fact id"
	if err.Error() != want {
		t.Fatalf("got %q want %q", err.Error(), want)
	}
}
