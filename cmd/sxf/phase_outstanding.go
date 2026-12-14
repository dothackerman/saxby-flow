package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const labelOutstandingNotified = "sxf-outstanding-notified"

func (s phaseSupervisor) noticeOutstandingWork(ctx context.Context, lead terminal, gitDir string) {
	if lead.Labels[labelOutstandingNotified] == "true" {
		return
	}
	var fallback string
	if attempt := lead.Labels[labelAttempt]; gitDir != "" && validIdentity(attempt) {
		fallback = filepath.Join(gitDir, "sxf-outstanding-"+attempt)
		if _, err := os.Stat(fallback); err == nil {
			return
		}
	}
	agents, err := s.phaseAssignments(ctx, lead)
	if err != nil {
		s.output.say("phase %s: could not inspect outstanding sub-agent work: %v", lead.Labels[labelPhase], err)
		return
	}
	var outstanding []string
	for _, agent := range agents {
		if !agent.unresolvedAssignment() {
			continue
		}
		name := agent.Labels["sxf-name"]
		if name == "" {
			name = agent.Name
		}
		if name == "" {
			name = agent.Address
		}
		state := agent.Status.State
		switch {
		case agent.lost():
			state = "lost (" + agent.Reason + ")"
		case agent.State != "live":
			state = agent.State
		case state == "":
			state = "no status reported"
		}
		line := fmt.Sprintf("%s (%s): %s (assignment %s)", name, agent.Address, state, agent.taskState())
		if detail := agent.assignmentStatus(); detail != "" {
			line += ". " + detail
		}
		if agent.cancelledAssignment() {
			line += ". Cancellation pending"
		} else if failure := agent.confirmedAgentFailure(); failure != "" {
			line += ". Confirmed agent failure: " + failure
		} else if agent.Labels["sxf-outcome"] == blockedVerdict {
			line += ". Reported blocked: " + agent.Labels["sxf-report"]
		}
		outstanding = append(outstanding, line)
	}
	if len(outstanding) == 0 {
		return
	}
	if err := s.hc.label(ctx, lead.Address, map[string]string{labelOutstandingNotified: "true"}); err != nil {
		if fallback == "" || os.WriteFile(fallback, nil, 0o600) != nil {
			s.output.say("phase %s: could not record that outstanding work was reported: %v", lead.Labels[labelPhase], err)
		}
	}
	slices.Sort(outstanding)
	s.output.say("phase %s: outstanding sub-agent work after the lead reported done. Live agents can still write.\n  %s",
		lead.Labels[labelPhase], strings.Join(outstanding, "\n  "))
}

func (t terminal) unresolvedAssignment() bool {
	if t.removed() || t.taskState() == taskStopped && t.Labels[labelStopCascade] == "" {
		return false
	}
	return t.taskState() != taskReported || t.Labels["sxf-outcome"] == blockedVerdict ||
		t.State == "live" && t.Status.State == "working" || t.cancelledAssignment()
}
