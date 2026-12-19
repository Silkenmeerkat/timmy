package aws

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/smithy-go"

	"github.com/Silkenmeerkat/timmy/internal/audit"
	"github.com/Silkenmeerkat/timmy/internal/config"
	"github.com/Silkenmeerkat/timmy/pkg/contracts"
)

const (
	auditActor = "scout:aws"
	// envTag is the resource tag that names an environment when the account is
	// not mapped in config.
	envTag = "env"
)

// deniedCodes are the API error codes AWS services use for missing IAM
// permissions. They differ per service.
var deniedCodes = []string{"AccessDenied", "AccessDeniedException", "UnauthorizedOperation", "UnauthorizedAccess"}

// emitter turns collected values into Facts for one account and region
// ("" region means a global service).
type emitter struct {
	cfg     config.Config
	clock   contracts.Clock
	audit   audit.Sink
	out     func(contracts.Fact)
	account string
	region  string
	// alarms is the CloudWatch alarm listing of this region; nil until a
	// complete listing succeeded, so a denied one never reads as "no alarms".
	alarms *alarmIndex
}

// ref builds the ResourceRef for a resource. The environment comes from the
// config's account mapping; the "env" tag is only a fallback so that a tag can
// never downgrade an account the operator marked as protected.
func (e *emitter) ref(kind, id string, tags map[string]string) contracts.ResourceRef {
	env, _, ok := e.cfg.EnvironmentForAWSAccount(e.account)
	if !ok {
		env = tags[envTag]
	}
	return contracts.ResourceRef{
		Provider: contracts.ProviderAWS, Kind: kind, ID: id,
		Region: e.region, Account: e.account, Environment: env, Tags: tags,
	}
}

// fact emits one Fact. A Fact that fails validation is audited and dropped.
func (e *emitter) fact(r contracts.ResourceRef, key string, value any, source string) {
	f, err := contracts.NewFact(r, key, value, source, e.clock.Now())
	if err != nil {
		_ = e.record("scout.invalid_fact", map[string]any{"kind": r.Kind, "id": r.ID, "key": key, "error": err.Error()})
		return
	}
	e.out(f)
}

// record appends an audit event. Failure to audit an invalid fact is
// deliberately not fatal: the fact was already dropped.
func (e *emitter) record(kind string, payload map[string]any) error {
	ev, err := contracts.NewAuditEvent(e.clock.Now(), kind, auditActor, payload)
	if err != nil {
		return err
	}
	return e.audit.Audit(ev)
}

// fail handles an API error. Permission errors are audited as
// scout.permission_gap and absorbed (nil) so collection continues; anything
// else is returned wrapped with the service and operation.
func (e *emitter) fail(service, op string, err error) error {
	if isCode(err, deniedCodes...) {
		var apiErr smithy.APIError
		errors.As(err, &apiErr)
		if aerr := e.record("scout.permission_gap", map[string]any{
			"service": service, "operation": op, "region": e.region,
			"account": e.account, "code": apiErr.ErrorCode(),
		}); aerr != nil {
			return fmt.Errorf("auditing permission gap for %s %s: %w", service, op, aerr)
		}
		return nil
	}
	return fmt.Errorf("%s %s: %w", service, op, err)
}

// isCode reports whether err is an AWS API error with one of codes.
func isCode(err error, codes ...string) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && slices.Contains(codes, apiErr.ErrorCode())
}

// rfc3339 formats t for Fact values.
func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// arn builds an EC2 ARN for a resource of the emitter's account and region.
func (e *emitter) arn(resource, id string) string {
	return fmt.Sprintf("arn:aws:ec2:%s:%s:%s/%s", e.region, e.account, resource, id)
}
