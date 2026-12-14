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

const agentDelegationDisabled = "delegation is disabled for this agent"

var agentNamePattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

func canDelegate(depth int) bool {
	return depth < 2
}

func canUseRoles(depth int) bool {
	return depth == 0
}

func startAgent(args []string, hc hcClient, out *terminalOutput) error {
	ctx := context.Background()
	parent, record, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if !canDelegate(depth) {
		return errors.New(agentDelegationDisabled)
	}
	if !canUseRoles(depth) {
		for _, arg := range args {
			if arg == "--" {
				break
			}
			if arg == "--role" || strings.HasPrefix(arg, "--role=") {
				return errors.New("only the lead can use --role. Supply both --model and --effort")
			}
		}
	}
	var roleName, modelName, effort, name, cwd string
	var messageArgs []string
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--role", "--model", "--effort", "--name", "--cwd":
			if seen[arg] {
				return fmt.Errorf("%s may only be supplied once", arg)
			}
			seen[arg] = true
			if i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "--") {
				return fmt.Errorf("%s requires a value", arg)
			}
			switch arg {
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
			messageArgs = append(messageArgs, arg)
		case "--":
			messageArgs = append(messageArgs, args[i:]...)
			i = len(args)
		default:
			if strings.HasPrefix(arg, "--") {
				return fmt.Errorf("unknown option %s", arg)
			}
			messageArgs = append(messageArgs, arg)
		}
	}
	task, err := agentMessage(messageArgs, os.Stdin, true)
	if err != nil {
		return err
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
		cwd = parent.Foreground.Cwd
		if cwd == "" {
			cwd = parent.Cwd
		}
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
	lockDir, err := agentLockDir(gitDir)
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(lockDir, record.RunID+"-"+record.Attempt+"-agents.lock"), os.O_CREATE|os.O_RDWR, 0o600)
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
		name = nextName(base, terms)
	} else {
		for _, term := range terms {
			if term.Name == name {
				return fmt.Errorf("agent name %q is already in use", name)
			}
		}
	}
	id, err := newIdentity()
	if err != nil {
		return err
	}
	parentID := parent.agentID()
	labels := map[string]string{"sxf-agent-id": id, "sxf-parent-id": parentID, "sxf-name": name, labelTask: taskPreparing, labelIssue: record.Issue, labelPhase: record.Phase.Name, labelWhere: "#" + record.Issue + " " + record.Phase.Name, labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": record.Checkout, "sxf-kind": record.Kind}
	scope := record.accessScope()
	run := runInfo{Executable: executable, EnvNames: scope.names, AccessFolders: scope.folders, GitDir: gitDir}
	m := model{modelName, effort}
	command := run.roleCommand(m)
	if transcript := m.newTranscript(); transcript != "" {
		labels[labelTranscript] = transcript
		command = append(command, "--session-id", strings.TrimPrefix(transcript, claudeTranscriptPrefix))
	}
	if _, _, _, _, err := resolveCaller(ctx, hc); err != nil {
		return err
	}
	out.plain("Allocated sub-agent " + name)
	address, err := hc.run(ctx, launch{name: nextName(name, all), cwd: cwd, parent: parent.Address, labels: labels, command: command})
	if err != nil {
		return fmt.Errorf("sub-agent %s: assignment was not submitted. Terminal creation could not be confirmed: %w. Check sxf agent status before retrying", name, err)
	}
	if address == "" {
		return fmt.Errorf("sub-agent %s: assignment was not submitted. Launch returned no terminal address. Check sxf agent status before retrying", name)
	}
	out.plain("Created terminal " + address + " for sub-agent " + name)
	notSubmitted := func(cause error) error {
		outcome := fmt.Errorf("sub-agent %s: assignment was not submitted: %w. %s You can start a replacement with a new name", name, cause, inspectAgent(name))
		if err := hc.label(ctx, address, map[string]string{labelTask: taskNotSubmitted, labelTaskDetail: cause.Error()}); err != nil {
			return errors.Join(outcome, fmt.Errorf("could not record startup outcome: %w", err))
		}
		return outcome
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		return notSubmitted(err)
	}
	event, err := hc.wait(ctx, address, reviveTimeout, false)
	if err != nil {
		return notSubmitted(fmt.Errorf("could not check startup readiness: %w", err))
	}
	if _, _, _, _, err := resolveCaller(ctx, hc); err != nil {
		return notSubmitted(err)
	}
	taskLock, err := lockAgentTask(record, id)
	if err != nil {
		return notSubmitted(err)
	}
	defer func() { _ = taskLock.Close() }()
	if err := checkAssignmentReadiness(ctx, hc, address, id, event); err != nil {
		return notSubmitted(err)
	}
	out.plain("Sub-agent " + name + " reported ready")
	if err := hc.label(ctx, address, map[string]string{labelTask: taskSending}); err != nil {
		return notSubmitted(fmt.Errorf("could not record the submission attempt: %w", err))
	}
	message := task + "\n\nReport your outcome with `sxf agent done [findings]` or `sxf agent blocked '<reason>'`. Run `sxf agent --help` for coordination."
	if err := hc.send(ctx, address, message); err != nil {
		switch classifySend(err) {
		case sendDidNotStart:
			return notSubmitted(fmt.Errorf("could not start the herdr send: %w", err))
		case sendUncertain:
			outcome := fmt.Errorf("sub-agent %s: assignment submission is uncertain: %w. %s Do not resend while delivery is uncertain", name, err, inspectAgent(name))
			return errors.Join(outcome, hc.label(ctx, address, map[string]string{labelTaskDetail: sendDetail(err)}))
		}
		detail := sendDetail(err)
		outcome := fmt.Errorf("sub-agent %s: assignment was rejected before submission: %s. %s You can start a replacement with a new name", name, detail, inspectAgent(name))
		return errors.Join(outcome, hc.label(ctx, address, map[string]string{labelTask: taskFailed, labelTaskDetail: detail}))
	}
	if err := hc.label(ctx, address, map[string]string{labelTask: taskSubmitted}); err != nil {
		return fmt.Errorf("sub-agent %s: assignment was submitted, but tracking could not be recorded: %w. %s Do not resend", name, err, inspectAgent(name))
	}
	out.plain("Assignment submitted to sub-agent " + name)
	return nil
}

func lockAgentTask(record *runRecord, id string) (*os.File, error) {
	if !validIdentity(id) {
		return nil, errors.New("invalid agent identity; ask your parent for help")
	}
	gitDir, err := command(context.Background(), record.Checkout, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	dir, err := agentLockDir(gitDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, record.Attempt+"-"+id+".lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func agentLockDir(gitDir string) (string, error) {
	dir := filepath.Join(gitDir, "sxf-agent-locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}
