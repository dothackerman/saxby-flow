package main

import (
	"errors"
	"fmt"
	"strings"
)

type phaseStopReason int

const (
	leadSilent phaseStopReason = iota
	leadWaiting
	leadError
	verdictNotDone
	verdictMissing
	worktreeDirty
	worktreeUnreadable
	leadExited
	leadPreparationFailed
	leadStartupFailed
	leadLaunchFailed
	verdictWatchFailed
)

type phaseStop struct {
	reason                 phaseStopReason
	cause                  error
	detail                 string
	descendantsInterrupted bool
}

func (s phaseStop) report(run runInfo, phase, address string) error {
	summary, guidance := s.message(run.Worktree)
	lines := []string{"phase " + phase + ": " + summary}
	next := "sxf " + run.Kind + " " + run.Issue + " --resume"
	continueRun := "Continue the run: " + next
	restart := "Start phase " + phase + " again with a fresh lead agent: " + next + " " + phase
	var commands []string
	switch s.reason {
	case leadExited:
		commands = []string{"Read the screen of the lead agent: " + run.HerdrCore.command("read", address), restart}
	case leadPreparationFailed, leadStartupFailed:
		if run.RefreshAccess {
			restart += " --refresh-access"
		}
		commands = []string{restart}
	case leadLaunchFailed, verdictWatchFailed:
		lines = append(lines, "sxf did not interrupt any agent.")
		commands = []string{continueRun, restart}
	default:
		lines = append(lines, "sxf did not interrupt the lead agent or its sub-agents.")
		if address != "" {
			commands = append(commands, "Open the lead agent: "+run.HerdrCore.command("attach", address))
		}
		commands = append(commands, continueRun)
	}

	lines = append(lines, guidance)
	if s.descendantsInterrupted {
		notice := "sxf attempted to interrupt working descendant agents before stopping; inspect and resume them after recovery."
		replaced := false
		for i, line := range lines {
			if strings.HasPrefix(line, "sxf did not interrupt") {
				lines[i] = notice
				replaced = true
			}
		}
		if !replaced {
			lines = append(lines, notice)
		}
	}
	lines = append(lines, commands...)
	if s.cause != nil {
		return fmt.Errorf("%s: %w\n%s", lines[0], s.cause, strings.Join(lines[1:], "\n"))
	}
	return errors.New(strings.Join(lines, "\n"))
}

func (s phaseStop) message(worktree string) (summary, guidance string) {
	switch s.reason {
	case leadSilent:
		return "lead agent reported no status for 2 minutes. The lead agent and its sub-agents can still be working with nothing watching them.",
			"Open the lead agent. If a dialog is waiting for an answer, answer it, then continue the run. If the lead agent is working, wait until its final message says the phase verdict is done, then continue the run. Running --resume too soon can send a message to the working lead agent and stop again after 2 minutes."
	case leadWaiting:
		return "lead agent is waiting for a human: " + s.detail,
			"Sub-agents can still be working. Answer in the lead agent, then continue the run."
	case leadError:
		return "lead agent reports an error. Sub-agents can still be working.",
			"Open the lead agent, then continue the run."
	case verdictNotDone:
		return "phase verdict: " + s.detail, "Remove the cause, then continue the run."
	case verdictMissing:
		return "lead agent stopped without setting its verdict label. Sub-agents or programs that send no status can still be running.",
			"Open the lead agent, then continue the run."
	case worktreeDirty:
		return "phase said done but left uncommitted changes in " + worktree,
			"Commit or remove the changes, then continue the run."
	case worktreeUnreadable:
		return "could not read the state of the run worktree", "Repair the run worktree, then continue the run."
	case leadExited:
		return "lead agent exited. Its sub-agents may still be present.", "Start the phase again with a fresh lead agent."
	case leadPreparationFailed:
		return "no lead agent started", "Remove the cause, then start the phase again with a fresh lead agent."
	case leadStartupFailed:
		return "lead agent stopped before model startup", "Correct the credentials, then start the phase again with a fresh lead agent."
	case leadLaunchFailed:
		return "sxf cannot tell whether a lead agent started",
			"Look in herdr for a lead agent for this phase. Continue the run if one is live. Otherwise, start the phase again with a fresh lead agent."
	case verdictWatchFailed:
		return "sxf cannot tell the state of the lead agent",
			"Look in herdr. Continue the run if the lead agent is live. Otherwise, start the phase again with a fresh lead agent."
	}
	panic("unknown phase stop reason")
}
