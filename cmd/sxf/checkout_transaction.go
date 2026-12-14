package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/dothackerman/saxby-flow/assets"
)

const (
	checkoutJournal = "sxf-install.pending"
	checkoutCleanup = "sxf-install.cleanup"
)

type checkoutUpdate struct {
	path  string
	stage func(string) error
}

type checkoutChange struct {
	Path    string
	Existed bool
}

type checkoutManifest struct {
	Parents []string
	Changes []checkoutChange
}

type checkoutTransaction struct {
	root, gitDir, storage string
}

func (t checkoutTransaction) journal(path string) string {
	return filepath.Join(t.gitDir, checkoutJournal, path)
}

const checkoutStoragePrefix = ".sxf-install-"

func (t checkoutTransaction) slot(name string) string {
	if t.storage != "" {
		return filepath.Join(t.storage, name)
	}
	return t.journal(name)
}

func (t *checkoutTransaction) prepareStorage() error {
	var root, journal syscall.Stat_t
	if err := syscall.Stat(t.root, &root); err != nil {
		return err
	}
	if err := syscall.Stat(t.journal(""), &journal); err != nil {
		return err
	}
	if root.Dev == journal.Dev {
		return nil
	}
	name := checkoutStoragePrefix + rand.Text()
	if err := replaceFile(t.journal("storage"), strings.NewReader(name), 0o600); err != nil {
		return err
	}
	t.storage = filepath.Join(t.root, name)
	if err := os.Mkdir(t.storage, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(t.storage, ".gitignore"), []byte("*\n"), 0o600)
}

func (t checkoutTransaction) storagePath(journal string) (string, error) {
	data, err := os.ReadFile(filepath.Join(journal, "storage"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name := string(data)
	if !strings.HasPrefix(name, checkoutStoragePrefix) || filepath.Base(name) != name || len(name) == len(checkoutStoragePrefix) {
		return "", fmt.Errorf("invalid checkout staging directory in %s", journal)
	}
	return filepath.Join(t.root, name), nil
}

func (t checkoutTransaction) apply(ctx context.Context, updates []checkoutUpdate, parents []string) error {
	if err := os.Mkdir(t.journal(""), 0o700); err != nil {
		return err
	}
	if err := t.prepareStorage(); err != nil {
		return err
	}
	manifest := checkoutManifest{Parents: parents}
	for i, update := range updates {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := os.Lstat(filepath.Join(t.root, update.path))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		manifest.Changes = append(manifest.Changes, checkoutChange{Path: update.path, Existed: err == nil})
		if update.stage != nil {
			if err := update.stage(t.slot("new-" + strconv.Itoa(i))); err != nil {
				return fmt.Errorf("cannot prepare %s: %w", update.path, err)
			}
		}
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if err := replaceFile(t.journal("manifest"), bytes.NewReader(data), 0o600); err != nil {
		return err
	}
	for _, parent := range parents {
		if err := os.Mkdir(filepath.Join(t.root, parent), 0o755); err != nil {
			return err
		}
	}
	for i, change := range manifest.Changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		dest := filepath.Join(t.root, change.Path)
		if change.Existed {
			if err := migrationRename(dest, t.slot("old-"+strconv.Itoa(i))); err != nil {
				return err
			}
		} else if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
			if err != nil {
				return err
			}
			return fmt.Errorf("%s appeared while preparing the migration", dest)
		}
		if updates[i].stage != nil {
			if err := migrationRename(t.slot("new-"+strconv.Itoa(i)), dest); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return t.finish()
}

func migrationRename(source, destination string) error {
	err := os.Rename(source, destination)
	if errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("keep the paths being installed on the same filesystem as the checkout root: %w", err)
	}
	return err
}

func (t checkoutTransaction) recover() (bool, error) {
	recovered, err := t.restore()
	if err != nil {
		return false, fmt.Errorf("could not recover the previous checkout: %w\nKeep %s. Resolve the reported problem and rerun the published installer to finish recovery", err, t.journal(""))
	}
	return recovered, nil
}

func (t checkoutTransaction) restore() (bool, error) {
	if err := t.cleanup(); err != nil {
		return false, err
	}
	info, err := os.Lstat(t.journal(""))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("move %s aside so the installer can create its recovery directory", t.journal(""))
	}
	data, err := os.ReadFile(t.journal("manifest"))
	recovered := err == nil
	switch {
	case recovered:
		var manifest checkoutManifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			return false, fmt.Errorf("cannot read %s: %w", t.journal("manifest"), err)
		}
		t.storage, err = t.storagePath(t.journal(""))
		if err != nil {
			return false, err
		}
		if t.storage != "" {
			info, err := os.Lstat(t.storage)
			if err != nil {
				return false, err
			}
			if !info.IsDir() {
				return false, fmt.Errorf("restore the staging directory at %s", t.storage)
			}
		}
		if err := t.rollback(manifest); err != nil {
			return false, err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return false, err
	}
	if err := t.finish(); err != nil {
		return false, err
	}
	if err := t.cleanup(); err != nil {
		return false, err
	}
	return recovered, nil
}

func (t checkoutTransaction) rollback(manifest checkoutManifest) error {
	for _, parent := range manifest.Parents {
		if !slices.Contains(checkoutParents, parent) {
			return fmt.Errorf("invalid recovery directory %q in %s", parent, t.journal("manifest"))
		}
	}
	for _, change := range manifest.Changes {
		if !validCheckoutChange(change.Path) {
			return fmt.Errorf("invalid recovery path %q in %s", change.Path, t.journal("manifest"))
		}
	}
	parents := append(slices.Clone(checkoutParents), ".sxf/bin")
	if _, err := missingCheckoutDirectories(t.root, parents); err != nil {
		return err
	}
	var failures []error
	for i, change := range slices.Backward(manifest.Changes) {
		if err := t.restoreChange(i, change); err != nil {
			failures = append(failures, fmt.Errorf("restore %s: %w", change.Path, err))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	for _, parent := range slices.Backward(manifest.Parents) {
		path := filepath.Join(t.root, parent)
		entries, err := os.ReadDir(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return err
		case len(entries) == 0:
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t checkoutTransaction) restoreChange(i int, change checkoutChange) error {
	dest := filepath.Join(t.root, change.Path)
	slot := "new-"
	if change.Existed {
		slot = "old-"
	}
	path := t.slot(slot + strconv.Itoa(i))
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if change.Existed {
		if err != nil {
			return nil
		}
		if err := os.RemoveAll(dest); err != nil {
			return err
		}
		return os.Rename(path, dest)
	}
	if err == nil {
		return nil
	}
	if err := os.Rename(dest, path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func validCheckoutChange(path string) bool {
	switch path {
	case "sxf", legacyBinaryPath, checkoutPinPath, ".sxf/.gitignore", sharedAccessPath, legacyEnvPath, ".sxf/config/spec.md", ".sxf/config/ticket.md":
		return true
	}
	dir := filepath.Dir(path)
	if filepath.Clean(path) != path || (dir != ".agents/skills" && dir != ".claude/skills") {
		return false
	}
	skill, err := fs.Stat(assets.Files, "skills/"+filepath.Base(path))
	return err == nil && skill.IsDir()
}

func (t checkoutTransaction) finish() error {
	return os.Rename(t.journal(""), filepath.Join(t.gitDir, checkoutCleanup))
}

func (t checkoutTransaction) cleanup() error {
	dir := filepath.Join(t.gitDir, checkoutCleanup)
	storage, err := t.storagePath(dir)
	if err != nil {
		return err
	}
	if storage != "" {
		if err := os.RemoveAll(storage); err != nil {
			return err
		}
	}
	return os.RemoveAll(dir)
}

func checkCheckoutMigration(dir string) error {
	gitDir := filepath.Join(dir, ".git")
	info, err := os.Stat(gitDir)
	if os.Getenv("GIT_DIR") != "" || err == nil && !info.IsDir() {
		gitDir, err = command(context.Background(), dir, "git", "rev-parse", "--absolute-git-dir")
		if err != nil {
			return fmt.Errorf("cannot check for interrupted checkout migration in %s: %w", dir, err)
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	_, err = os.Lstat((checkoutTransaction{gitDir: gitDir}).journal("manifest"))
	switch {
	case err == nil:
		return fmt.Errorf("checkout migration in progress or interrupted in %s; rerun the published installer from that checkout to recover", dir)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return err
	}
}
