// Package aws is the AWS check pack: 20 deterministic checks that read the
// Facts emitted by the AWS (and Terraform) scouts. Importing the package for
// side effects registers them with pkg/check.
//
// Checks never read the clock. Checks that need "now" use the CollectedAt of
// the Fact they judge, which the scout stamped from its injected clock.
package aws
