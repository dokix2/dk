package commandv1

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ScheduledJob describes a repeatable use of a declared action. The catalog
// cannot supply executables, native labels, enablement or user approval.
type ScheduledJob struct {
	Title    string          `json:"title"`
	Action   string          `json:"action"`
	Input    json.RawMessage `json:"input,omitempty"`
	Every    string          `json:"every,omitempty"`
	At       []string        `json:"at,omitempty"`
	Timezone string          `json:"timezone,omitempty"`
}

var intervalText = regexp.MustCompile(`^([0-9]+(\.[0-9]+)?(h|m|s))+$`)
var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
var zoneName = regexp.MustCompile(`^[A-Za-z0-9_+.-]+(/[A-Za-z0-9_+.-]+)*$`)

func validJobs(jobs map[string]ScheduledJob, actions map[string]string) bool {
	if jobs != nil && (len(jobs) == 0 || len(jobs) > 32) {
		return false
	}
	for key, job := range jobs {
		if !ValidID(key) || actions[job.Action] == "" || !job.valid() {
			return false
		}
	}
	return true
}

func (job ScheduledJob) valid() bool {
	if job.Title == "" || strings.TrimSpace(job.Title) != job.Title || !utf8.ValidString(job.Title) ||
		utf8.RuneCountInString(job.Title) > 96 || strings.ContainsFunc(job.Title, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return false
	}
	if job.Input != nil && (len(job.Input) > 8192 || !ValidInput(job.Input)) {
		return false
	}
	return job.ValidCadence()
}

// ValidCadence also checks an override supplied by a user of the host.
func (job ScheduledJob) ValidCadence() bool {
	if job.Every != "" {
		interval, err := time.ParseDuration(job.Every)
		return err == nil && intervalText.MatchString(job.Every) && interval >= time.Minute && interval <= 31*24*time.Hour && interval%time.Second == 0 && job.At == nil && job.Timezone == ""
	}
	if len(job.At) < 1 || len(job.At) > 48 || len(job.Timezone) > 80 || !zoneName.MatchString(job.Timezone) || strings.Contains(job.Timezone, "..") {
		return false
	}
	seen := map[string]bool{}
	for _, at := range job.At {
		if !clockTime.MatchString(at) || seen[at] {
			return false
		}
		seen[at] = true
	}
	return true
}
