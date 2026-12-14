package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	root, gitDir string
}

func (t checkoutTransaction) journal(path string) string {
	return filepath.Join(t.gitDir, checkoutJournal, path)
}

func (t checkoutTransaction) apply(ctx context.Context, updates []checkoutUpdate, parents []string) error {
	if err := os.Mkdir(t.journal(""), 0o700); err != nil {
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
			if err := update.stage(t.journal("new-" + strconv.Itoa(i))); err != nil {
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
			if err := migrationRename(dest, t.journal("old-"+strconv.Itoa(i))); err != nil {
				return err
			}
		} else if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
			if err != nil {
				return err
			}
			return fmt.Errorf("%s appeared while preparing the migration", dest)
		}
		if updates[i].stage != nil {
			if err := migrationRename(t.journal("new-"+strconv.Itoa(i)), dest); err != nil {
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
		return fmt.Errorf("the checkout paths and its Git directory must be on the same filesystem for installation: %w", err)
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
	path := t.journal(slot + strconv.Itoa(i))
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
	return os.RemoveAll(filepath.Join(t.gitDir, checkoutCleanup))
}

func checkCheckoutMigration(dir string) error {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); errors.Is(err, fs.ErrNotExist) && os.Getenv("GIT_DIR") == "" {
		return nil
	}
	gitDir, err := command(context.Background(), dir, "git", "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil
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
