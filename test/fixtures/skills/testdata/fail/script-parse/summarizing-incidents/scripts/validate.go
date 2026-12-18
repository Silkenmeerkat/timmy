// Package validate checks incident summaries produced by the skill.
package validate

// MaxChars is the longest summary, in bytes, the template allows.
const MaxChars = 1200

// Validate returns one message per problem with output.
func Validate(output any) []string {
	s, ok := output.(string)
	if !ok {
		return []string{"summary must be a string"}
	}
	if len(s) > MaxChars {
		return []string{"summary is too long"}
	}
	return nil
}
func (
