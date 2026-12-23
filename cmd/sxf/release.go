package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const checkoutPinPath = ".sxf/version"

func checkoutPin(dir string) (string, string, error) {
	for {
		if err := checkCheckoutMigration(dir); err != nil {
			return "", "", err
		}
		pin, err := readCheckoutPin(dir)
		if err != nil || pin != "" {
			return dir, pin, err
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

func selectRelease(args []string) (string, error) {
	if len(args) == 0 || args[0] == "agent" || args[0] == "agent-env" || args[0] == codexWatcherCommand || args[0] == "configure" || args[0] == "install" || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		return "", nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	root, pin, err := checkoutPin(dir)
	if err != nil {
		return "", err
	}
	if root == "" {
		if args[0] == "ticket" || args[0] == "spec" {
			return "", errors.New("no sxf version pin found; run sxf install in the repository root")
		}
		return "", nil
	}
	inv, parseErr := parseArgs(args)
	var records issueRunRecords
	var dedicated bool
	if parseErr == nil {
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return "", err
		}
		selectedRunLock, err = lockWorkItem(root, inv)
		if err != nil {
			return "", err
		}
		records, err = loadIssueRunRecords(root, inv)
		if err != nil {
			return "", err
		}
		if inv.Resume && records.requested != nil {
			dedicated = records.requested.HerdrCore != nil
		} else {
			dedicated, err = dedicatedCoreConfigured(root)
			if err != nil {
				return "", err
			}
		}
		if record := records.requested; inv.Resume && record != nil && record.Version != pin {
			if !selectedRunLock.inherited {
				newTerminalOutput(time.Now).plainError(fmt.Errorf("run uses recorded sxf version %s; checkout pins %s", record.Version, pin))
			}
			if record.Version == "dev" {
				return "", fmt.Errorf("run requires unpublished sxf version dev; restore the executable that started it")
			}
			pin = record.Version
		}
	}
	path, err := ensureRelease(pin)
	if err != nil {
		return "", err
	}
	current, err := os.Executable()
	if err != nil {
		return "", err
	}
	current, err = filepath.EvalSymlinks(current)
	if err != nil {
		return "", err
	}
	selected, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if args[0] == "ticket" || args[0] == "spec" {
		if err := os.Chdir(root); err != nil {
			return "", err
		}
	}
	if current == selected {
		return selected, nil
	}
	if inv.RefreshAccess {
		ctx, cancel := context.WithTimeout(context.Background(), launchTimeout)
		defer cancel()
		help, err := command(ctx, root, selected, "--help")
		if err != nil {
			return "", fmt.Errorf("could not check --refresh-access support in sxf %s: %w", pin, err)
		}
		if !strings.Contains(help, "--refresh-access") {
			return "", fmt.Errorf("sxf %s does not support --refresh-access; resuming uses the run's recorded release", pin)
		}
	}
	if selectedRunLock != nil {
		if record := records.requested; !dedicated && (record == nil || !inv.Resume || record.SharedCore == nil) {
			ctx, hc := context.Background(), newHCClient()
			if err := records.checkAgents(ctx, hc, root, inv); err != nil {
				return "", err
			}
			if record != nil && inv.Resume {
				if err := record.verifyLegacyCore(ctx, hc, inv); err != nil {
					return "", err
				}
			}
		}
		if err := selectedRunLock.handoff(inv.Resume); err != nil {
			return "", err
		}
	}
	return "", syscall.Exec(selected, append([]string{selected}, args...), os.Environ())
}
