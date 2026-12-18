// Package aws is Timmy's read-only AWS scout. It turns the state of an AWS
// account into Facts (see FactKeys) using only Describe/List/Get calls. Each
// service has one collector file that declares the narrow client interface it
// needs, so the safety scan (rule 2) and the IAM policy cross-check can see
// exactly which API calls exist.
package aws
