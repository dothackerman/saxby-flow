package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
)

var (
	selectedRunLock   *supervisorLock
	processIssueLocks sync.Map
)

const (
	issueLockEnv          = "SXF_ISSUE_LOCK_FD"
	legacyWorkflowLockEnv = "SXF_SUPERVISOR_LOCK_FD"
)

type supervisorLock struct {
	issuePath                    string
	issueFD, workflowFD, otherFD int
	inherited                    bool
}

func lockWorkItem(root string, inv invocation) (_ *supervisorLock, err error) {
	dir := filepath.Join(root, ".sxf", "runs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "issue-"+inv.Issue+".lock")
	locked := func(err error) error {
		return fmt.Errorf("cannot start supervisor for %s #%s: work item is locked: %w", inv.Kind, inv.Issue, err)
	}
	if _, held := processIssueLocks.LoadOrStore(path, true); held {
		return nil, locked(syscall.EAGAIN)
	}
	lock := &supervisorLock{issuePath: path, issueFD: -1, workflowFD: -1, otherFD: -1}
	defer func() {
		if err != nil {
			lock.close()
			if err == syscall.EAGAIN || err == syscall.EACCES {
				err = locked(err)
			}
		}
	}()
	lock.issueFD, lock.inherited, err = openSupervisorLock(path, issueLockEnv)
	if err != nil {
		return nil, err
	}
	if err := syscall.FcntlFlock(uintptr(lock.issueFD), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK}); err != nil {
		return nil, err
	}
	lock.workflowFD, err = lockLegacyWorkflow(dir, inv.Kind, inv.Issue, legacyWorkflowLockEnv)
	if err != nil {
		return nil, err
	}
	lock.otherFD, err = lockLegacyWorkflow(dir, otherWorkflow(inv.Kind), inv.Issue, "")
	if err != nil {
		return nil, err
	}
	return lock, nil
}

func lockLegacyWorkflow(dir, kind, issue, env string) (int, error) {
	fd, _, err := openSupervisorLock(filepath.Join(dir, kind+"-"+issue+".lock"), env)
	if err != nil {
		return -1, err
	}
	return fd, syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
}

func openSupervisorLock(path, env string) (int, bool, error) {
	value := os.Getenv(env)
	if value == "" {
		fd, err := syscall.Open(path, syscall.O_CLOEXEC|syscall.O_CREAT|syscall.O_RDWR, 0o600)
		if err != nil {
			return -1, false, &os.PathError{Op: "open", Path: path, Err: err}
		}
		return fd, false, nil
	}
	_ = os.Unsetenv(env)
	fd, err := strconv.Atoi(value)
	if err != nil || fd < 3 {
		return -1, false, fmt.Errorf("invalid inherited supervisor lock")
	}
	var actual, expected syscall.Stat_t
	if err := syscall.Fstat(fd, &actual); err != nil {
		return -1, false, fmt.Errorf("invalid inherited supervisor lock: %w", err)
	}
	if err := syscall.Stat(path, &expected); err != nil || actual.Dev != expected.Dev || actual.Ino != expected.Ino {
		return -1, false, fmt.Errorf("inherited supervisor lock does not match work item")
	}
	syscall.CloseOnExec(fd)
	return fd, true, nil
}

func (lock *supervisorLock) close() {
	for _, fd := range []int{lock.otherFD, lock.workflowFD, lock.issueFD} {
		if fd >= 0 {
			_ = syscall.Close(fd)
		}
	}
	processIssueLocks.Delete(lock.issuePath)
}

func (lock *supervisorLock) handoff(resume bool) error {
	if resume {
		if err := exportLock(lock.workflowFD, legacyWorkflowLockEnv); err != nil {
			return err
		}
	}
	return exportLock(lock.issueFD, issueLockEnv)
}

func exportLock(fd int, env string) error {
	_, _, err := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFD, 0)
	if err != 0 {
		return err
	}
	return os.Setenv(env, strconv.Itoa(fd))
}

func otherWorkflow(kind string) string {
	if kind == "ticket" {
		return "spec"
	}
	return "ticket"
}
