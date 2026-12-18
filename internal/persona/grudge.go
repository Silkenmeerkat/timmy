package persona

import "fmt"

// Grudge thresholds, counted in scans that saw the same Finding.
const (
	// grudgeStart is the second sighting: a repeat finding is no longer news.
	grudgeStart = 2
	// grudgeLoud is the fourth sighting: two ignored reminders is enough for caps.
	grudgeLoud = 4
)

// Escalate makes line louder for a Finding seen timesSeen times. Below the
// second sighting it returns line unchanged. The extra words are fixed
// strings that pass Lint, and only ever mention the count.
func Escalate(line string, timesSeen int) string {
	if timesSeen < grudgeStart {
		return line
	}
	if timesSeen < grudgeLoud {
		return fmt.Sprintf("Again. %s I have now seen this %d times.", line, timesSeen)
	}
	return fmt.Sprintf("AGAIN. %s I have now seen this %d times. I am writing this down.", line, timesSeen)
}
