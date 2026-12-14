package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func checkoutPin(dir string) (string, string, error) {
	for {
		data, err := os.ReadFile(filepath.Join(dir, ".sxf", "version"))
		if err == nil {
			pin := strings.TrimSpace(string(data))
			if !validRelease(pin) {
				return "", "", fmt.Errorf("invalid sxf version pin in %s; restore a published release tag", filepath.Join(dir, ".sxf", "version"))
			}
			return dir, pin, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", nil
		}
		dir = parent
	}
}

func validRelease(v string) bool {
	if v == "" || v == "." || v == ".." || strings.HasPrefix(v, "-") || v == "dev" {
		return false
	}
	for _, c := range v {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func releasePath(v string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if runtime.GOOS == "darwin" {
		data = filepath.Join(home, "Library", "Application Support")
	} else if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(data, "sxf", "releases", v)
	if resolved, e := filepath.EvalSymlinks(dir); e == nil {
		dir = resolved
	} else if !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	return filepath.Join(dir, "sxf_"+runtime.GOOS+"_"+runtime.GOARCH), nil
}

func ensureRelease(v string) (string, error) {
	path, err := releasePath(v)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
		return path, ensureReleaseEntry(path)
	}
	tmp, err := os.MkdirTemp("", "sxf-release-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	binary := filepath.Base(path)
	cmd := exec.Command("gh", "release", "download", v, "-R", "dothackerman/saxby-flow", "-p", binary, "-p", "checksums.txt", "-D", tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("cannot download sxf release %s: %s: %w", v, strings.TrimSpace(string(out)), err)
	}
	checks, err := os.ReadFile(filepath.Join(tmp, "checksums.txt"))
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(tmp, binary))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	found := 0
	for line := range strings.SplitSeq(string(checks), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == binary {
			found++
			if fields[0] != hex.EncodeToString(sum[:]) {
				return "", fmt.Errorf("incorrect checksum for %s", binary)
			}
		}
	}
	if found != 1 {
		return "", fmt.Errorf("missing or ambiguous checksum for %s", binary)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".sxf-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(0o755)
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return "", err
	}
	if err = os.Link(f.Name(), path); err != nil {
		if info, e := os.Stat(path); e != nil || info.Mode()&0o111 == 0 {
			return "", err
		}
	}
	return path, ensureReleaseEntry(path)
}

func ensureReleaseEntry(path string) error {
	entry := filepath.Join(filepath.Dir(path), "sxf")
	if err := os.Symlink(filepath.Base(path), entry); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	target, err := filepath.EvalSymlinks(entry)
	if err != nil || target != path {
		return fmt.Errorf("invalid release entry %s; repair the sxf release", entry)
	}
	return nil
}

func selectRelease(args []string) error {
	if len(args) == 0 || args[0] == "agent" || args[0] == "agent-env" || args[0] == codexWatcherCommand || args[0] == "configure" || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		return nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if args[0] == "install" {
		data, e := os.ReadFile(filepath.Join(dir, ".sxf", "version"))
		if e == nil && !validRelease(strings.TrimSpace(string(data))) {
			return fmt.Errorf("invalid sxf version pin in %s; restore a published release tag", filepath.Join(dir, ".sxf", "version"))
		}
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if slices.Contains(args[1:], "--upgrade") || errors.Is(e, os.ErrNotExist) {
			return nil
		}
		pin := strings.TrimSpace(string(data))
		path, e := ensureRelease(pin)
		if e != nil {
			return e
		}
		current, e := os.Executable()
		if e != nil {
			return e
		}
		current, e = filepath.EvalSymlinks(current)
		if e != nil {
			return e
		}
		if current != path {
			return syscall.Exec(path, append([]string{path}, args...), os.Environ())
		}
		return nil
	}
	root, pin, err := checkoutPin(dir)
	if err != nil {
		return err
	}
	if root == "" {
		if args[0] == "ticket" || args[0] == "spec" {
			return errors.New("no sxf version pin found; run sxf install in the repository root")
		}
		return nil
	}
	if inv, e := parseArgs(args); e == nil && inv.Resume {
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
		inherited, e := inheritedRunLock(root, inv)
		if e != nil {
			return e
		}
		if !inherited {
			lock, e := lockWorkItem(root, inv)
			if e != nil {
				return e
			}
			selectedRunLock = lock
		}
		record, e := loadRunRecord(root, inv)
		if e != nil {
			return e
		}
		if record != nil && record.Version != pin {
			if !inherited {
				newTerminalOutput(time.Now).plainError(fmt.Errorf("run uses recorded sxf version %s; checkout pins %s", record.Version, pin))
			}
			if record.Version == "dev" {
				return fmt.Errorf("run requires unpublished sxf version dev; restore the executable that started it")
			}
			pin = record.Version
		}
	}
	path, err := ensureRelease(pin)
	if err != nil {
		return err
	}
	current, err := os.Executable()
	if err != nil {
		return err
	}
	current, err = filepath.EvalSymlinks(current)
	if err != nil {
		return err
	}
	selected, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if args[0] == "ticket" || args[0] == "spec" {
		if err := os.Chdir(root); err != nil {
			return err
		}
	}
	if current == selected {
		return nil
	}
	if selectedRunLock != nil {
		fd := int(selectedRunLock.Fd())
		_, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFD, 0)
		if e != 0 {
			return e
		}
		if err := os.Setenv(inheritedLockEnv, strconv.Itoa(fd)); err != nil {
			return err
		}
	}
	return syscall.Exec(selected, append([]string{selected}, args...), os.Environ())
}
