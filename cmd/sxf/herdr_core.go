package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

type checkoutCore struct {
	Session   string `json:"session"`
	Socket    string `json:"socket"`
	StateHome string `json:"state_home"`
	ID        string `json:"id"`
}

func checkoutSession(root string) string {
	digest := sha256.Sum256([]byte(root))
	return fmt.Sprintf("sxf-%x", digest[:10])
}

func (c checkoutCore) validFor(root string) bool {
	return c.Session == checkoutSession(root) && filepath.Base(c.Socket) == c.Session+".sock" &&
		c.validRoute()
}

func (c checkoutCore) validRoute() bool {
	return validHerdrSession(c.Session) && cleanAbsolutePath(c.Socket) && cleanAbsolutePath(c.StateHome)
}

func validHerdrSession(session string) bool {
	return filepath.IsLocal(session) && filepath.Base(session) == session && session != "." && strings.TrimSpace(session) == session &&
		!strings.ContainsAny(session, `\:*?"<>|`) && !strings.ContainsFunc(session, unicode.IsControl)
}

func cleanAbsolutePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path
}

func (c checkoutCore) stateDir() string {
	return filepath.Join(c.StateHome, "herdr-core", c.Session)
}

func (c checkoutCore) routingEnv() []string {
	return []string{"HC_SESSION=" + c.Session, "HC_SOCKET=" + c.Socket, "XDG_STATE_HOME=" + c.StateHome}
}

func (c *checkoutCore) command(args ...string) string {
	if c == nil {
		return shellCommand(append([]string{"hc"}, args...))
	}
	return shellCommand(slices.Concat([]string{"env", "-u", "HC_TERMINAL_ID", "-u", "HC_TERMINAL_SOCKET", "-u", "HC_SCOPE"}, c.routingEnv(), []string{"hc"}, args))
}

func (c checkoutCore) client(names []string, extra ...string) hcClient {
	env := agentEnvironment(os.Environ(), names)
	env = slices.DeleteFunc(env, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORTERM", "XDG_STATE_HOME":
			return true
		}
		return strings.HasPrefix(name, "HC_") || strings.HasPrefix(name, "HERDR")
	})
	return c.routedClient(newHCClient(), append(env, extra...))
}

func (c checkoutCore) routedClient(hc hcClient, env []string) hcClient {
	hc.core = &c
	hc.env = append(env, c.routingEnv()...)
	return hc
}

func (c checkoutCore) sharedClient(hc hcClient) (hcClient, string) {
	terminal := os.Getenv("HC_TERMINAL_ID")
	if os.Getenv("HC_TERMINAL_SOCKET") != c.Socket {
		terminal = ""
	}
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "HC_TERMINAL_ID", "HC_TERMINAL_SOCKET", "HC_SCOPE":
			return terminal == ""
		default:
			return false
		}
	})
	return c.routedClient(hc, env), terminal
}

func herdrStateHome() (string, error) {
	if state := os.Getenv("XDG_STATE_HOME"); state != "" {
		return resolvedPath(state), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return resolvedPath(filepath.Join(home, ".local", "state")), nil
}

func sharedRunCore(ctx context.Context, hc hcClient) (*checkoutCore, error) {
	stateHome, err := herdrStateHome()
	if err != nil {
		return nil, err
	}
	core := checkoutCore{StateHome: stateHome, Session: strings.TrimSpace(os.Getenv("HC_SESSION")), Socket: os.Getenv("HC_SOCKET")}
	if core.Session == "" {
		core.Session = "default"
	}
	if !validHerdrSession(core.Session) {
		return nil, errors.New("cannot identify the shared Herdr session. Inspect it with hc ls --all")
	}
	explicitSocket := core.Socket != ""
	if !explicitSocket {
		lock := filepath.Join(core.stateDir(), "core.lock")
		endpoint, err := os.ReadFile(lock)
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("cannot identify the shared Herdr core because %s is missing. Check XDG_STATE_HOME or set HC_SOCKET to the core's socket before retrying", lock)
		}
		if err != nil {
			return nil, err
		}
		core.Socket = string(endpoint)
	}
	if core.Socket != "" {
		core.Socket, err = filepath.Abs(core.Socket)
		if err != nil {
			return nil, err
		}
	}
	if !core.validRoute() {
		return nil, errors.New("cannot identify the shared Herdr route. Inspect it with hc ls --all")
	}
	core.ID, err = answeringCoreID(ctx, hc, "status")
	if err != nil {
		return nil, core.recoveryError("could not identify the core answering on the socket")
	}
	if !explicitSocket {
		if id, err := core.stateID(); err != nil || id != core.ID {
			return nil, core.recoveryError("the answering core differs from the Herdr state for this session")
		}
	}
	return &core, nil
}

func (c checkoutCore) verifyShared(ctx context.Context, hc hcClient) error {
	stateID, err := c.stateID()
	if err != nil || stateID != c.ID {
		conn, err := net.DialTimeout("unix", c.Socket, time.Second)
		if err != nil {
			return c.recoveryError("the recorded Herdr state or socket is unavailable")
		}
		_ = conn.Close()
	}
	if id, err := answeringCoreID(ctx, hc, "status"); err != nil || id != c.ID {
		return c.recoveryError("the recorded socket could not be verified as the original core")
	}
	return nil
}

func (c checkoutCore) recoveryError(reason string) error {
	return fmt.Errorf("cannot verify original Herdr core %s: %s. Inspect %s and %s before retrying", c.Session, reason, c.Socket, c.stateDir())
}

type herdrCoreStatus struct {
	Core    struct{ ID string }
	Live    *int
	Holders []struct{ Terminals *int }
}

func readCoreStatus(ctx context.Context, hc hcClient, args ...string) (herdrCoreStatus, error) {
	var status herdrCoreStatus
	answer, err := hc.call(ctx, args...)
	if err != nil {
		return status, err
	}
	if json.Unmarshal([]byte(answer), &status) != nil || !validIdentity(status.Core.ID) {
		return status, errors.New("no valid Herdr core identity in the response")
	}
	return status, nil
}

func answeringCoreID(ctx context.Context, hc hcClient, operation string) (string, error) {
	status, err := readCoreStatus(ctx, hc, "server", operation, "--json")
	return status.Core.ID, err
}

func lockCheckoutCore(ctx context.Context, root string) (*os.File, error) {
	path := filepath.Join(root, ".sxf", "runs", "herdr-core.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			break
		}
		if err = sleep(ctx, 100*time.Millisecond); err != nil {
			break
		}
	}
	_ = file.Close()
	return nil, fmt.Errorf("lock checkout Herdr core: %w", err)
}

func selectCheckoutCore(ctx context.Context, root string, recorded *checkoutCore, names []string, out *terminalOutput) (*checkoutCore, func(), error) {
	lock, err := lockCheckoutCore(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	core, err := startCheckoutCore(ctx, root, recorded, names, out)
	if err != nil {
		_ = lock.Close()
		return nil, nil, err
	}
	return core, sync.OnceFunc(func() { _ = lock.Close() }), nil
}

func startCheckoutCore(ctx context.Context, root string, recorded *checkoutCore, names []string, out *terminalOutput) (*checkoutCore, error) {
	path := filepath.Join(root, ".sxf", "runs", "herdr-core.json")
	core, err := loadCheckoutCore(path, root, recorded)
	if err != nil {
		return nil, err
	}
	if core.ID == "" {
		if err := core.checkUnclaimedPaths(); err != nil {
			return nil, core.ownershipError(err)
		}
	}
	reachable, err := verifyCoreSocket(core.Socket)
	if err != nil {
		return nil, core.ownershipError(err)
	}
	stateID, err := core.stateID()
	if err != nil {
		return nil, core.ownershipError(err)
	}
	if core.ID != stateID {
		return nil, core.ownershipError(errors.New("the Herdr state identity changed or is missing"))
	}

	starting, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	hc := core.client(names)
	id, err := answeringCoreID(starting, hc, "start")
	if err != nil {
		if starting.Err() != nil {
			return nil, core.ownershipError(fmt.Errorf("explicit Herdr start did not finish: %w", starting.Err()))
		}
		return nil, core.ownershipError(errors.New("hc server start failed; check that hc supports explicit startup and inspect the core's state"))
	}
	if stateID == "" {
		stateID, err = core.stateID()
	}
	if err != nil || stateID != id {
		return nil, core.ownershipError(errors.New("the core answering on the socket differs from the checkout's Herdr state"))
	}
	if err := core.checkPendingRefresh(starting, hc, root); err != nil {
		return nil, err
	}
	if core.ID == "" {
		core.ID = stateID
		if err := saveLocalJSON(path, core); err != nil {
			return nil, err
		}
	} else if recorded == nil {
		reason, err := core.refreshEnvironment(starting, hc, root, names, "")
		if err != nil {
			return nil, err
		}
		if reason != "" && !reachable {
			out.plainError(fmt.Errorf("WARNING: dedicated Herdr core %s was unreachable before startup. Its previous environment may be lost. New terminals may receive current shell values. Skipped refresh because %s", core.Session, reason))
		} else if reason != "" {
			out.plainError(fmt.Errorf("WARNING: reusing the environment of dedicated Herdr core %s because %s. Recent shell environment changes may not apply", core.Session, reason))
		}
	}
	return core, nil
}

func loadCheckoutCore(path, root string, recorded *checkoutCore) (*checkoutCore, error) {
	var core checkoutCore
	data, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(data, &core) != nil || !core.validFor(root) || (core.ID != "" && !validIdentity(core.ID)) {
			return nil, fmt.Errorf("cannot verify dedicated Herdr core ownership; inspect %s", path)
		}
		if recorded != nil && *recorded != core {
			return nil, core.ownershipError(errors.New("the run record and checkout core registration differ"))
		}
		return &core, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if recorded != nil {
		return nil, fmt.Errorf("cannot verify original Herdr core; restore the checkout registration %s", path)
	}

	core.Session = checkoutSession(root)
	core.StateHome, err = herdrStateHome()
	if err != nil {
		return nil, err
	}
	if !cleanAbsolutePath(core.StateHome) {
		return nil, errors.New("dedicated Herdr cores require an absolute XDG_STATE_HOME")
	}
	socketDirName := fmt.Sprintf("sxf-herdr-%d", os.Getuid())
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(runtimeDir) || len(filepath.Join(runtimeDir, socketDirName, core.Session+".holder.00000000.sock")) > 103 {
		runtimeDir = "/tmp"
	}
	core.Socket = filepath.Join(runtimeDir, socketDirName, core.Session+".sock")
	if err := core.checkUnclaimedPaths(); err != nil {
		return nil, core.ownershipError(err)
	}
	if _, err := verifyCoreSocket(core.Socket); err != nil {
		return nil, core.ownershipError(err)
	}
	if err := saveLocalJSON(path, core); err != nil {
		return nil, err
	}
	return &core, nil
}

func (c checkoutCore) checkUnclaimedPaths() error {
	for _, target := range []string{c.stateDir(), c.Socket} {
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("cannot reserve existing or inaccessible path %s", target)
		}
	}
	return nil
}

func verifyCoreSocket(socket string) (bool, error) {
	dir := filepath.Dir(socket)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return false, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return false, err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Getuid() || info.Mode().Perm() != 0o700 || !info.IsDir() {
		return false, fmt.Errorf("socket directory %s must be private and owned by this user", dir)
	}
	endpoint, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if endpoint.Mode()&os.ModeSocket == 0 {
		return false, errors.New("the socket path is occupied by another file")
	}
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if errors.Is(err, syscall.ECONNREFUSED) {
		return false, nil
	}
	if err != nil {
		return false, errors.New("the socket exists but does not accept connections")
	}
	return true, conn.Close()
}

func (c checkoutCore) stateID() (string, error) {
	endpoint, err := os.ReadFile(filepath.Join(c.stateDir(), "core.lock"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if len(endpoint) != 0 {
		path, err := filepath.Abs(string(endpoint))
		if err != nil || path != c.Socket {
			return "", errors.New("the Herdr state points to a different socket")
		}
	}
	data, err := os.ReadFile(filepath.Join(c.stateDir(), "core.json"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var identity struct{ ID string }
	if json.Unmarshal(data, &identity) != nil || !validIdentity(identity.ID) {
		return "", errors.New("invalid Herdr state identity")
	}
	return identity.ID, nil
}

func (c checkoutCore) ownershipError(err error) error {
	return fmt.Errorf("cannot verify or start dedicated Herdr core %s: %w; inspect %s and %s before retrying", c.Session, err, c.Socket, c.stateDir())
}
