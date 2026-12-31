package main

import (
	"os"
	"path/filepath"
	"strings"
)

// journalBase returns the directory whose .ctxlog/ is used when running in cwd.
func journalBase(cwd, home string) string {
	// Parents of a symlinked cwd are not the parents of its target.
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}

	checkout := checkoutRoot(cwd)
	if checkout == "" {
		return cwd
	}
	root := mainWorktree(checkout)
	if sameDir(root, home) { // ~/.ctxlog is the -global journal
		return cwd
	}

	for dir := cwd; ; dir = filepath.Dir(dir) {
		if fi, err := os.Stat(filepath.Join(dir, ".ctxlog")); err == nil && fi.IsDir() {
			return dir
		}
		if dir == checkout {
			return root
		}
	}
}

func checkoutRoot(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// mainWorktree returns checkout itself for a submodule or a bare repository.
func mainWorktree(checkout string) string {
	// .git is a file only in linked worktrees and submodules.
	data, err := os.ReadFile(filepath.Join(checkout, ".git"))
	if err != nil {
		return checkout
	}
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return checkout
	}
	gitDir = resolveFrom(checkout, gitDir)

	// Submodules have no commondir.
	data, err = os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return checkout
	}
	commonDir := resolveFrom(gitDir, strings.TrimSpace(string(data)))
	if filepath.Base(commonDir) != ".git" {
		return checkout
	}
	return filepath.Dir(commonDir)
}

func resolveFrom(base, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

func sameDir(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	return err == nil && os.SameFile(fa, fb)
}
