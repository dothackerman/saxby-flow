package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type phaseSupervisor struct {
	hc             hcClient
	output         *terminalOutput
	pause          func(context.Context, time.Duration) error
	parentTerminal string
}

func newPhaseSupervisor(hc hcClient, out *terminalOutput, pause func(context.Context, time.Duration) error) phaseSupervisor {
	return phaseSupervisor{hc: hc, output: out, pause: pause, parentTerminal: os.Getenv("HC_TERMINAL_ID")}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (s phaseSupervisor) resumePoint(ctx context.Context, run runInfo, phases []phase) (start int, lead string, err error) {
	latest, err := s.latestLead(ctx, run)
	if err != nil {
		return 0, "", err
	}
	start, err = phaseIndex(phases, latest.Labels[labelPhase])
	if err != nil {
		return 0, "", err
	}
	if latest.Labels[labelVerdict] != "done" {
		return start, latest.Address, nil
	}
	if err := s.continueAgents(ctx, run, phases[start].Name, latest.Address, true); err != nil {
		return 0, "", err
	}
	if stop := checkClean(ctx, run.Worktree); stop != nil {
		return 0, "", stop.report(run, phases[start].Name, latest.Address)
	}
	return start + 1, "", nil
}

func (s phaseSupervisor) runPhase(ctx context.Context, run runInfo, p phase, address string) (err error) {
	started := time.Now()
	stopSpinner := s.output.spin(ctx, p.Name, started)
	defer stopSpinner()
	fresh := address == ""
	if fresh {
		var stop *phaseStop
		address, stop = s.start(ctx, p, run)
		if stop != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("run #%s: stopped before the lead agent of phase %s started", run.Issue, p.Name)
			}
			return stop.report(run, p.Name, address)
		}
	}
	defer func() {
		if ctx.Err() != nil {
			stopSpinner()
			s.output.say("%s", interruptNotice(p.Name))
			leadOutcome, interruptErr := s.interruptAgents(context.WithoutCancel(ctx), address)
			stopped := stoppedError(run, p.Name, address, leadOutcome, interruptErr)
			if _, incomplete := errors.AsType[*resumeReport](err); incomplete {
				err = errors.Join(err, stopped)
			} else {
				err = stopped
			}
		}
	}()
	s.output.say("phase %s: lead agent %s. Open it with hc attach %s", p.Name, address, address)
	if fresh {
		s.show(ctx, address)
		if s.parentTerminal != "" {
			_ = s.hc.label(ctx, s.parentTerminal, phaseLabels(run, p))
		}
	} else if err := s.continueAgents(ctx, run, p.Name, address, false); err != nil {
		return err
	}
	if stop := s.waitVerdict(ctx, address); stop != nil {
		return stop.report(run, p.Name, address)
	}
	if stop := checkClean(ctx, run.Worktree); stop != nil {
		return stop.report(run, p.Name, address)
	}
	stopSpinner()
	s.output.say("phase %s: done in %s", p.Name, time.Since(started).Truncate(time.Second))
	return nil
}

func (s phaseSupervisor) start(ctx context.Context, p phase, run runInfo) (string, *phaseStop) {
	terms, err := s.hc.list(ctx, nil)
	if err != nil {
		return "", &phaseStop{reason: leadPreparationFailed, cause: err}
	}
	prompt, err := buildPrompt(p, run)
	if err != nil {
		return "", &phaseStop{reason: leadPreparationFailed, cause: err}
	}
	name := nextName("run"+run.Issue+"-"+p.Name, terms)
	labels := phaseLabels(run, p)
	labels[labelLead] = "true"
	command := append(run.agentCommand(p.Lead), prompt)
	if err := ctx.Err(); err != nil {
		return "", &phaseStop{reason: leadPreparationFailed, cause: err}
	}
	launch, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	address, err := s.hc.run(launch, name, run.Worktree, labels, command)
	if err != nil {
		return "", &phaseStop{reason: leadLaunchFailed, cause: err}
	}
	if address == "" {
		return "", &phaseStop{reason: leadLaunchFailed, cause: errors.New("hc run returned no lead agent address")}
	}
	return address, nil
}

func phaseLabels(run runInfo, p phase) map[string]string {
	return map[string]string{
		labelIssue: run.Issue,
		labelPhase: p.Name,
		labelWhere: "#" + run.Issue + " " + p.Name,
	}
}

func (s phaseSupervisor) show(ctx context.Context, address string) {
	for range 6 {
		placed, err := s.hc.placeTab(ctx, address)
		if placed || errors.Is(err, exec.ErrNotFound) {
			break
		}
		if s.pause(ctx, 500*time.Millisecond) != nil {
			break
		}
	}
	_ = s.hc.releaseKeep(ctx, address)
}

func (s phaseSupervisor) waitVerdict(ctx context.Context, address string) *phaseStop {
	quiet := 0
	countedTurn := 0
	for ctx.Err() == nil {
		event, err := s.hc.wait(ctx, address, 120*time.Second, false)
		if err != nil {
			return &phaseStop{reason: verdictWatchFailed, cause: err}
		}
		switch event.Reason {
		case "exit":
			return &phaseStop{reason: leadExited}
		case "timeout":
			lead, err := s.hc.get(ctx, address)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			if !lead.Reported {
				return &phaseStop{reason: leadSilent}
			}
		}
		switch event.Status {
		case "blocked":
			lead, err := s.hc.get(ctx, address)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			return &phaseStop{reason: leadWaiting, detail: lead.humanWaitDetail()}
		case "error":
			return &phaseStop{reason: leadError}
		case "done", "idle":
			if event.Turn == 0 {
				if err := s.pause(ctx, 2*time.Second); err != nil {
					return &phaseStop{reason: verdictWatchFailed, cause: err}
				}
				continue
			}
			if event.Turn != countedTurn {
				quiet = 0
				countedTurn = event.Turn
			}
			lead, err := s.hc.get(ctx, address)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			switch verdict := lead.Labels[labelVerdict]; verdict {
			case "done":
				return nil
			case "":
			default:
				return &phaseStop{reason: verdictNotDone, detail: verdict}
			}
			children, err := s.hc.children(ctx, address)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			working := false
			for _, child := range children {
				if child.Status.State == "working" {
					working = true
					break
				}
			}
			if working {
				quiet = 0
				if _, err := s.hc.wait(ctx, address, 600*time.Second, true); err != nil {
					return &phaseStop{reason: verdictWatchFailed, cause: err}
				}
				continue
			}
			quiet++
			if quiet > 3 {
				return &phaseStop{reason: verdictMissing}
			}
			if err := s.pause(ctx, 20*time.Second); err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
		}
	}
	return &phaseStop{reason: verdictWatchFailed, cause: ctx.Err()}
}

func (s phaseSupervisor) latestLead(ctx context.Context, run runInfo) (terminal, error) {
	terms, err := s.hc.list(ctx, map[string]string{labelIssue: run.Issue, labelLead: "true"})
	var latest terminal
	if err != nil {
		return latest, err
	}
	for _, t := range terms {
		if t.State != "live" || t.Cwd != run.Worktree {
			continue
		}
		lead, err := s.hc.get(ctx, t.Address)
		if err != nil {
			return latest, err
		}
		if latest.Address == "" || lead.CreatedMS > latest.CreatedMS {
			latest = lead
		}
	}
	if latest.Address == "" {
		return latest, errors.New("no live lead agent for this run. Start a fresh lead with --resume <phase>")
	}
	return latest, nil
}

func (s phaseSupervisor) interruptAgents(ctx context.Context, address string) (string, error) {
	children, err := s.hc.children(ctx, address)
	problems := []error{err}
	var working []terminal
	for _, child := range children {
		if child.Status.State != "working" {
			continue
		}
		working = append(working, child)
	}
	var group sync.WaitGroup
	failures := make([]error, len(working))
	for i, child := range working {
		group.Go(func() { failures[i] = s.interruptChild(ctx, child) })
	}
	group.Wait()
	problems = append(problems, failures...)
	leadOutcome, err := s.interruptLead(ctx, address)
	return leadOutcome, errors.Join(append(problems, err)...)
}

func (s phaseSupervisor) interruptLead(ctx context.Context, address string) (string, error) {
	outcome, err := s.hc.interrupt(ctx, address)
	if outcome == "exited" {
		return outcome, nil
	}

	subject := "lead agent " + address
	inspect := "Inspect it in herdr before retrying --resume."
	if pauseErr := s.pause(ctx, 15*time.Second); pauseErr != nil {
		return "", fmt.Errorf("%s: could not finish checking the interruption: %w. %s", subject, errors.Join(err, pauseErr), inspect)
	}
	lead, checkErr := s.hc.get(ctx, address)
	if checkErr != nil {
		return "", fmt.Errorf("%s: could not check its state after interrupting: %w. %s", subject, errors.Join(err, checkErr), inspect)
	}
	if lead.State == "finished" {
		return "exited", nil
	}
	if lead.Status.State == "working" {
		outcome, err = s.hc.interrupt(ctx, address)
	}

	if err != nil {
		return "", fmt.Errorf("%s: could not confirm interruption: %w. %s", subject, err, inspect)
	}
	switch outcome {
	case "stopped", "exited":
		return outcome, nil
	case "still_working":
		return outcome, fmt.Errorf("%s: herdr reports still_working after the interruption attempt. %s", subject, inspect)
	default:
		return outcome, fmt.Errorf("%s: herdr returned an unknown interruption outcome %q. %s", subject, outcome, inspect)
	}
}

func (s phaseSupervisor) interruptChild(ctx context.Context, child terminal) error {
	address := child.Address
	pending := child.Labels[labelInterrupted] == continuationPending
	if !pending {
		labels := map[string]string{labelInterrupted: interruptionRequested}
		if err := s.hc.label(ctx, address, labels); err != nil {
			if err := s.hc.label(ctx, address, labels); err != nil {
				guidance := "Inspect the sub-agent with hc attach " + address + ". If you stop it manually and confirm it needs a continue message, use " +
					markChildReady(address) + " before retrying --resume."
				return fmt.Errorf("sub-agent %s: skipped interruption because sxf could not record the attempt: %w\n%s", address, err, guidance)
			}
		}
	}
	outcome, err := s.hc.interrupt(ctx, address)
	if err != nil {
		return fmt.Errorf("sub-agent %s: could not confirm interruption: %w\n%s", address, err, inspectChild(address, false))
	}
	switch outcome {
	case "exited":
		return nil
	case "stopped":
		if !pending {
			if err := s.hc.label(ctx, address, map[string]string{labelInterrupted: continuationReady}); err != nil {
				return fmt.Errorf("sub-agent %s: could not record the confirmed interruption: %w\n%s", address, err, inspectChild(address, false))
			}
		}
		return nil
	default:
		return fmt.Errorf("sub-agent %s: herdr did not confirm interruption (outcome %q)\n%s", address, outcome, inspectChild(address, false))
	}
}

func interruptNotice(phase string) string {
	return fmt.Sprintf("phase %s: Ctrl-C received. Interrupting the lead agent and its sub-agents. This takes 15 to 60 seconds. They stay open in herdr.\n"+
		"phase %[1]s: Press Ctrl-C again to stop sxf at once. Agents not yet interrupted then keep working and nothing watches them.", phase)
}

func stoppedError(run runInfo, phase, address, leadOutcome string, interruptErr error) error {
	summary := fmt.Sprintf("run #%s: stopped in phase %s", run.Issue, phase)
	lines := []string{summary + ". The agents are interrupted and stay open in herdr."}
	if interruptErr != nil {
		lines = []string{summary + ", but interrupting the agents failed. Some may still be working.", interruptErr.Error()}
	} else if leadOutcome == "exited" {
		lines = []string{summary + "."}
	}
	next := fmt.Sprintf("./sxf %s %s --resume", run.Kind, run.Issue)
	if leadOutcome == "exited" {
		lines = append(lines, "Lead agent "+address+" exited.", "Read the screen of the lead agent: hc read "+address,
			"Start phase "+phase+" again with a fresh lead agent: "+next+" "+phase)
	} else {
		lines = append(lines, "Open the lead agent: hc attach "+address, "Continue the run: "+next)
	}
	return errors.New(strings.Join(lines, "\n"))
}

func checkClean(ctx context.Context, worktree string) *phaseStop {
	status, err := command(ctx, worktree, "git", "status", "--porcelain")
	if err != nil {
		return &phaseStop{reason: worktreeUnreadable, cause: err}
	}
	if status != "" {
		return &phaseStop{reason: worktreeDirty}
	}
	return nil
}
