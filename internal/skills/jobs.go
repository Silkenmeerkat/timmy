package skills

import "github.com/Silkenmeerkat/timmy/pkg/contracts"

// jobSkills maps each job type to the built-in skill that does its work.
// The mapping is deterministic: built-in jobs never select skills by
// description.
var jobSkills = map[contracts.JobType]string{
	contracts.JobRankFindings:    "ranking-resilience-findings",
	contracts.JobChainStories:    "ranking-resilience-findings",
	contracts.JobPersonaVoice:    "writing-timmy-voice",
	contracts.JobDraftExperiment: "drafting-chaos-experiments",
	contracts.JobRemediation:     "writing-remediations",
}

// SkillForJob returns the name of the built-in skill for job.
func SkillForJob(job contracts.JobType) (string, bool) {
	name, ok := jobSkills[job]
	return name, ok
}

// JobsOf returns the job types served by the named skill, in canonical job
// order. Contributor skills serve none.
func JobsOf(skill string) []contracts.JobType {
	var jobs []contracts.JobType
	for _, job := range contracts.AllJobTypes() {
		if jobSkills[job] == skill {
			jobs = append(jobs, job)
		}
	}
	return jobs
}
