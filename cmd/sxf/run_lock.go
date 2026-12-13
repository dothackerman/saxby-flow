package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

var (
	selectedRunLock *os.File
	inheritedLockFD int
)

const inheritedLockEnv = "SXF_SUPERVISOR_LOCK_FD"

func inheritedRunLock(root string, inv invocation) (bool, error) {
	value := os.Getenv(inheritedLockEnv)
	if value == "" {
		return false, nil
	}
	_ = os.Unsetenv(inheritedLockEnv)
	fd, err := strconv.Atoi(value)
	if err != nil || fd < 3 {
		return false, fmt.Errorf("invalid inherited supervisor lock")
	}
	var actual, expected syscall.Stat_t
	if err := syscall.Fstat(fd, &actual); err != nil {
		return false, fmt.Errorf("invalid inherited supervisor lock: %w", err)
	}
	if err := syscall.Stat(filepath.Join(root, ".sxf", "runs", inv.Kind+"-"+inv.Issue+".lock"), &expected); err != nil || actual.Dev != expected.Dev || actual.Ino != expected.Ino {
		return false, fmt.Errorf("inherited supervisor lock does not match work item")
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return false, fmt.Errorf("invalid inherited supervisor lock: %w", err)
	}
	syscall.CloseOnExec(fd)
	inheritedLockFD = fd
	return true, nil
}

func lockWorkItem(root string, inv invocation) (*os.File, error) {
	dir := filepath.Join(root, ".sxf", "runs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, inv.Kind+"-"+inv.Issue+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("cannot start supervisor for %s #%s: work item is locked: %w", inv.Kind, inv.Issue, err)
	}
	return file, nil
}
