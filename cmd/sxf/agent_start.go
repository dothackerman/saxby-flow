package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

var agentNamePattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

func startAgent(args []string, hc hcClient, out *terminalOutput) error {
	var roleName, modelName, effort, name, cwd string
	var messageArgs []string
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--role", "--model", "--effort", "--name", "--cwd":
			option := args[i]
			if seen[option] {
				return fmt.Errorf("%s may only be supplied once", option)
			}
			seen[option] = true
			if i+1 >= len(args) || args[i+1] == "" {
				return fmt.Errorf("%s requires a value", option)
			}
			switch option {
			case "--role":
				roleName = args[i+1]
			case "--model":
				modelName = args[i+1]
			case "--effort":
				effort = args[i+1]
			case "--name":
				name = args[i+1]
			case "--cwd":
				cwd = args[i+1]
			}
			i++
		case "--stdin":
			messageArgs = append(messageArgs, args[i])
		case "--":
			messageArgs = append(messageArgs, args[i+1:]...)
			i = len(args)
		default:
			if strings.HasPrefix(args[i], "--") {
				return fmt.Errorf("unknown option %s", args[i])
			}
			messageArgs = append(messageArgs, args[i])
		}
	}
	task, err := agentMessage(messageArgs, os.Stdin, true)
	if err != nil {
		return err
	}
	ctx := context.Background()
	parent, record, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if depth >= 2 {
		return errors.New("delegation limit reached; ask your parent for help")
	}
	if roleName != "" {
		if modelName != "" || effort != "" {
			return errors.New("a role cannot be combined with model or effort")
		}
		for _, role := range record.Phase.Roles {
			if role.Name == roleName {
				modelName, effort = role.Model.Name, role.Model.Effort
				break
			}
		}
		if modelName == "" {
			return fmt.Errorf("unknown role %q", roleName)
		}
	} else if !validModel.MatchString(modelName + ":" + effort) {
		return errors.New("supply both --model and --effort")
	}
	if name != "" && !agentNamePattern.MatchString(name) {
		return errors.New("name must contain 1–32 lowercase letters, digits, hyphens or underscores")
	}
	if cwd == "" {
		cwd = parent.Cwd
	} else if cwd, err = filepath.Abs(cwd); err != nil {
		return err
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return fmt.Errorf("working directory: %w", err)
	}
	if !info.IsDir() {
		return errors.New("working directory is not a directory")
	}
	gitDir, err := command(ctx, record.Checkout, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(record.Checkout, ".sxf", "runs", record.Kind+"-"+record.Issue+"-agents.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	terms, err := hc.listAll(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt})
	if err != nil {
		return err
	}
	all, err := hc.list(ctx, nil)
	if err != nil {
		return err
	}
	for i := range terms {
		term, getErr := hc.get(ctx, terms[i].Address)
		if getErr != nil {
			return getErr
		}
		if logicalName := term.Labels["sxf-name"]; logicalName != "" {
			terms[i].Name = logicalName
		}
		terms[i].State = "live"
	}
	if name == "" {
		base := roleName
		if base == "" {
			base = "agent"
		}
		name = nextName(base, append(terms, all...))
	} else {
		for _, term := range append(terms, all...) {
			if term.Name == name {
				return fmt.Errorf("agent name %q is already in use", name)
			}
		}
	}
	id, err := newIdentity()
	if err != nil {
		return err
	}
	parentID := parent.Labels["sxf-agent-id"]
	if depth == 0 {
		parentID = "lead"
	}
	labels := map[string]string{"sxf-agent-id": id, "sxf-parent-id": parentID, "sxf-name": name, labelIssue: record.Issue, labelPhase: record.Phase.Name, labelWhere: "#" + record.Issue + " " + record.Phase.Name, labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": record.Checkout, "sxf-kind": record.Kind}
	run := runInfo{Executable: executable, EnvNames: record.EnvNames}
	roots := append([]string{gitDir}, record.WritableFolders...)
	m := model{modelName, effort}
	command := run.agentCommand(m, roots)
	if transcript := m.newTranscript(); transcript != "" {
		labels[labelTranscript] = transcript
		command = append(command, "--session-id", strings.TrimPrefix(transcript, claudeTranscriptPrefix))
	}
	address, err := hc.run(ctx, launch{name: name, cwd: cwd, parent: parent.Address, labels: labels, command: command})
	if err != nil {
		return fmt.Errorf("could not confirm sub-agent launch; inspect before retrying: %w", err)
	}
	if address == "" {
		return errors.New("sub-agent launch returned no address; inspect before retrying")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		return err
	}
	out.plain("Started sub-agent " + name)
	supervisor := newPhaseSupervisor(hc, out, sleep)
	if err := supervisor.awaitReady(ctx, address); err != nil {
		return fmt.Errorf("sub-agent %s did not become ready: %w", name, err)
	}
	message := task + "\n\nReport your outcome with `sxf agent done [findings]` or `sxf agent blocked '<reason>'`. If reviewing, include findings and a complete coverage list in your report. Run `sxf agent --help` for coordination."
	if err := hc.send(ctx, address, message); err != nil {
		if classifySend(err) == sendUncertain {
			return fmt.Errorf("task delivery to %s is uncertain; inspect it before retrying: %w", name, err)
		}
		return fmt.Errorf("task was not delivered to %s: %w", name, err)
	}
	return nil
}
