package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func checkRoot(ctx context.Context, dir string) error {
	top, err := command(ctx, dir, "git", "rev-parse", "--show-toplevel")
	root, e := filepath.EvalSymlinks(dir)
	if err != nil || e != nil || root != top {
		return errors.New("start in the root of a git repo (install git and run git init if needed)")
	}
	return nil
}

func originURL(ctx context.Context, dir string) (string, error) {
	remote, err := command(ctx, dir, "git", "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	if host, path, ok := strings.Cut(remote, ":"); ok && !strings.Contains(host, "/") && !strings.HasPrefix(path, "//") {
		remote = "ssh://" + host + "/" + path
	}
	rest, ok := strings.CutPrefix(remote, "ssh://")
	if !ok {
		return remote, nil
	}
	authority, path, _ := strings.Cut(rest, "/")
	user, hostPort := "", authority
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		user, hostPort = authority[:i+1], authority[i+1:]
	}
	host, port := hostPort, ""
	if !strings.HasPrefix(hostPort, "[") {
		if h, p, found := strings.Cut(hostPort, ":"); found {
			host, port = h, ":"+p
		}
	}
	if host == "" || strings.HasPrefix(host, "[") || strings.HasPrefix(host, "-") {
		return remote, nil
	}
	out, err := command(ctx, dir, "ssh", "-G", "--", user+host)
	if err != nil {
		return remote, nil
	}
	for line := range strings.SplitSeq(out, "\n") {
		if name, found := strings.CutPrefix(line, "hostname "); found && strings.TrimSpace(name) != "" {
			host = strings.TrimSpace(name)
			break
		}
	}
	if strings.EqualFold(host, "ssh.github.com") {
		host = "github.com"
	}
	return "ssh://" + user + host + port + "/" + path, nil
}

func installCheckout(ctx context.Context, dir string, args []string, upgrade bool, out *terminalOutput) error {
	if err := checkRoot(ctx, dir); err != nil {
		return err
	}
	gitDir, err := command(ctx, dir, "git", "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	lock, err := lockCheckout(gitDir)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	transaction := checkoutTransaction{root: dir, gitDir: gitDir}
	recovered, err := transaction.recover()
	if err != nil {
		return err
	}
	if recovered {
		out.plain("Restored the previous checkout after an interrupted migration.")
	}
	if _, err := missingCheckoutDirectories(dir, checkoutParents); err != nil {
		return fmt.Errorf("correct the checkout location and rerun the installer: %w", err)
	}
	pin, err := readCheckoutPin(dir)
	if err != nil {
		return err
	}
	if pin != "" && !upgrade {
		if err := selectInstallRelease(pin, args, lock); err != nil {
			return fmt.Errorf("cannot repair %s at %s; restore a published release tag or retry the download: %w", checkoutPinPath, pin, err)
		}
	}
	return install(ctx, transaction, out)
}

func readCheckoutPin(dir string) (string, error) {
	path := filepath.Join(dir, checkoutPinPath)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
	}
	if err == nil && info.Mode().IsRegular() {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("cannot read %s; restore the pin from Git and rerun the installer: %w", path, err)
		}
		if pin := strings.TrimSpace(string(data)); validRelease(pin) {
			return pin, nil
		}
	}
	return "", fmt.Errorf("invalid sxf version pin in %s; restore a file containing a published release tag and rerun the installer", path)
}

const checkoutLockEnv = "SXF_CHECKOUT_LOCK_FD"

func lockCheckout(gitDir string) (*os.File, error) {
	path := filepath.Join(gitDir, "sxf-install.lock")
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if value, ok := os.LookupEnv(checkoutLockEnv); ok {
		_ = os.Unsetenv(checkoutLockEnv)
		if err := inheritCheckoutLock(value, int(lock.Fd())); err != nil {
			_ = lock.Close()
			return nil, err
		}
		return lock, nil
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("another installer is migrating this checkout; wait for it to finish and rerun the installer")
		}
		return nil, fmt.Errorf("cannot lock checkout migration: %w", err)
	}
	return lock, nil
}

func inheritCheckoutLock(value string, expected int) error {
	fd, err := strconv.Atoi(value)
	if err != nil || fd < 3 || fd == expected {
		return errors.New("invalid inherited checkout migration lock")
	}
	var actual, file syscall.Stat_t
	if syscall.Fstat(fd, &actual) != nil || syscall.Fstat(expected, &file) != nil ||
		actual.Dev != file.Dev || actual.Ino != file.Ino || syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("invalid inherited checkout migration lock")
	}
	if err := syscall.Dup2(fd, expected); err != nil {
		return err
	}
	syscall.CloseOnExec(expected)
	return syscall.Close(fd)
}

func selectInstallRelease(pin string, args []string, lock *os.File) error {
	path, err := ensureRelease(pin)
	if err != nil {
		return err
	}
	current, err := os.Executable()
	if err != nil {
		return err
	}
	current, err = filepath.EvalSymlinks(current)
	if err != nil || current == path {
		return err
	}
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, lock.Fd(), syscall.F_SETFD, 0)
	if errno != 0 {
		return errno
	}
	if err := os.Setenv(checkoutLockEnv, strconv.FormatUint(uint64(lock.Fd()), 10)); err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{path}, args...), os.Environ())
}

func install(ctx context.Context, transaction checkoutTransaction, out *terminalOutput) error {
	dir := transaction.root
	var checks []error
	checks = append(checks, checkRoot(ctx, dir))
	if _, err := command(ctx, dir, "gh", "auth", "status"); err != nil {
		checks = append(checks, errors.New("install gh and sign in with gh auth login"))
	}
	remote, err := originURL(ctx, dir)
	if err == nil {
		_, err = command(ctx, dir, "gh", "repo", "view", remote, "--json", "nameWithOwner")
	}
	if err != nil {
		checks = append(checks, errors.New("set origin to a GitHub remote that your gh account can reach"))
	}
	if _, err := exec.LookPath("hc"); err != nil {
		checks = append(checks, errors.New("install hc and put it on PATH"))
	}
	foundHarness := false
	for program := range harnesses {
		if _, err := exec.LookPath(program); err == nil {
			foundHarness = true
			break
		}
	}
	if !foundHarness {
		checks = append(checks, errors.New("install at least one of claude, codex, or pi and put it on PATH"))
	}
	if err := errors.Join(checks...); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return installProject(ctx, transaction, executable, out)
}

func replaceFile(path string, source io.Reader, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sxf-install-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = io.Copy(tmp, source)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
