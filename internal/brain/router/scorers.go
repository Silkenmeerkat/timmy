package router

// Scorers turn one model call into the Outcome.Success value (0 to 1) for
// its job. They are pure functions of facts the caller has already computed
// (did the output parse, how many stories survived validation), so the router
// does not depend on the packages that own those checks.

// ScoreDraftExperiment scores a DRAFT_EXPERIMENT call: 1 only if the output
// parsed and passed the Referee schema on the first try.
func ScoreDraftExperiment(parsed, passedRefereeSchema bool) float64 {
	return boolScore(parsed && passedRefereeSchema)
}

// ScoreValidatedFraction scores CHAIN_STORIES and RANK_FINDINGS calls: the
// fraction of the model's items (stories or ranked findings) that survived
// the skill's validator. No items scores 0; counts are clamped into range.
func ScoreValidatedFraction(total, valid int) float64 {
	if total <= 0 || valid <= 0 {
		return 0
	}
	if valid >= total {
		return 1
	}
	return float64(valid) / float64(total)
}

// ScorePersonaVoice scores a PERSONA_VOICE call: 1 if the text passed
// persona lint.
func ScorePersonaVoice(passedLint bool) float64 { return boolScore(passedLint) }

// ScoreRemediation scores a REMEDIATION call: 1 if the output parsed and
// references the finding's resource.
func ScoreRemediation(parsed, referencesResource bool) float64 {
	return boolScore(parsed && referencesResource)
}

func boolScore(ok bool) float64 {
	if ok {
		return 1
	}
	return 0
}
