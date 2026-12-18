// Package validate checks incident summaries produced by the skill.
package validate

// MaxWords is the longest summary the template allows.
const MaxWords = 120

// Validate returns one message per problem with output.
func Validate(output any) []string {
	s, ok := output.(string)
	if !ok {
		return []string{"summary must be a string"}
	}
	if len(s) > MaxWords*10 {
		return []string{"summary is too long"}
	}
	return nil
}
func (
