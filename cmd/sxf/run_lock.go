package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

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
