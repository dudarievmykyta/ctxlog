package main

import (
	"os"
	"path/filepath"
	"strings"
)

// journalBase returns the directory whose .ctxlog/ is used when running in cwd.
//
// Inside a git repository this is the nearest directory, from cwd up to the
// root of the current checkout, that already has a .ctxlog/. If there is none,
// it is the root of the main worktree, so linked worktrees share one journal.
//
// Outside a repository it is cwd itself. The same goes for a repository rooted
// at home (dotfiles), where .ctxlog/ is the -global journal.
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
	if sameDir(checkout, home) || sameDir(root, home) {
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

// checkoutRoot returns the nearest directory from dir upwards that contains
// .git, or "" if there is none.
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

// mainWorktree returns the root of the main worktree of the repository that
// checkout belongs to. It returns checkout itself when that is the main
// worktree, a submodule, or a worktree of a bare repository.
func mainWorktree(checkout string) string {
	// In a linked worktree .git is a file: "gitdir: <main>/.git/worktrees/<name>".
	// In a main worktree it is a directory and ReadFile fails.
	data, err := os.ReadFile(filepath.Join(checkout, ".git"))
	if err != nil {
		return checkout
	}
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return checkout
	}
	gitDir = resolveFrom(checkout, gitDir)

	// Only linked worktrees have commondir; submodules do not.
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
