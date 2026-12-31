package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func mkdir(t *testing.T, elem ...string) string {
	t.Helper()
	dir := filepath.Join(elem...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	// Git hooks export GIT_DIR and the like, which would point these commands
	// at the developer's own repository.
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
	cmd.Env = append(env,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestJournalBase(t *testing.T) {
	// t.TempDir is behind a symlink on macOS, journalBase returns real paths.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mkdir(t, home, ".ctxlog")

	repo := mkdir(t, home, "repo")
	git(t, repo, "init", "-q")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	sub := mkdir(t, repo, "a", "b")
	legacy := mkdir(t, repo, "legacy")
	mkdir(t, legacy, ".ctxlog")

	worktree := filepath.Join(home, "worktree")
	git(t, repo, "worktree", "add", "-q", worktree)
	nested := filepath.Join(repo, "worktrees", "nested")
	git(t, repo, "worktree", "add", "-q", nested)

	bare := filepath.Join(home, "bare.git")
	git(t, home, "clone", "-q", "--bare", repo, bare)
	bareWorktree := filepath.Join(home, "bare-worktree")
	git(t, bare, "worktree", "add", "-q", "-b", "other", bareWorktree)

	plain := mkdir(t, home, "plain", "sub")
	mkdir(t, home, "plain", ".ctxlog")

	link := filepath.Join(home, "link")
	if err := os.Symlink(sub, link); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, cwd, home, want string
	}{
		{"subdirectory uses repo root", sub, home, repo},
		{"existing journal wins", mkdir(t, legacy, "x"), home, legacy},
		{"worktree uses main worktree", mkdir(t, worktree, "a"), home, repo},
		{"worktree nested in the repo", nested, home, repo},
		{"worktree of a bare repo", mkdir(t, bareWorktree, "a"), home, bareWorktree},
		{"outside git uses cwd", plain, home, plain},
		{"symlinked cwd", link, home, repo},
		{"repo at home uses cwd", sub, repo, sub},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := journalBase(tt.cwd, tt.home); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestSubdirectoryAppendIsVisibleFromRoot(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	sub := mkdir(t, repo, "sub")

	cmd := exec.Command(os.Args[0], "append", "-shard=s", "-msg=from sub")
	cmd.Dir = sub
	cmd.Env = append(os.Environ(), "CTXLOG_RUN_MAIN=1", "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("append: %v, output: %s", err, out)
	}
	if !strings.Contains(string(out), filepath.Join(filepath.Base(repo), ".ctxlog", "s.jsonl")) {
		t.Fatalf("output %q does not show the journal path", out)
	}
	if _, err := os.Stat(filepath.Join(repo, ".ctxlog", "s.jsonl")); err != nil {
		t.Fatal(err)
	}
}
