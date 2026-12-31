// ctxlog — a lightweight CLI tool for persistent, sharded context logging.
//
// Stores JSONL entries in .ctxlog/<shard>.jsonl at the root of the git
// repository, or in the current working directory outside of one. Uses BSD
// flock for cross-process safety.
package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/dudarievmykyta/ctxlog/memory"
)

//go:embed skills/claude/SKILL.md
var claudeSkill []byte

// version is set at release time via -ldflags "-X main.version=...".
var version = ""

func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `ctxlog — persistent, sharded context logging for AI agent sessions

Usage:
  ctxlog <command> [flags]

Commands:
  append    Append a new entry to a shard
  read      Read recent entries from a shard
  search    Search entries in a shard by substring
  list      List shards, most recently updated first
  update    Update an existing entry by line number
  delete    Delete an entry by line number
  clear     Remove an entire shard file
  install   Install agent skill (-type=claude)
  version   Print the ctxlog version

Global flags:
  -global    Use ~/.ctxlog/ instead of the project's .ctxlog/

The project's .ctxlog/ is at the root of the git repository, shared by all its
worktrees. An existing .ctxlog/ closer to the current directory wins. Outside
git it is <cwd>/.ctxlog/.

Flags by command:

  append  -shard=<name>  -msg=<text>  [-agent=<id>]  [-global]
  read    -shard=<name>  [-lines=10]  [-global]
  search  -shard=<name>  -term=<text>  [-global]
  list    [-global]
  update  -shard=<name>  -line=<num>  -msg=<new_text>  [-global]
  delete  -shard=<name>  -line=<num>  [-global]
  clear   -shard=<name>  [-global]

Examples:
  ctxlog append -shard="auth-refactor" -msg="switched to JWT middleware" -agent="claude"
  ctxlog read   -shard="auth-refactor" -lines=5
  ctxlog search -shard="auth-refactor" -term="jwt"
  ctxlog list
  ctxlog append -global -shard="notes" -msg="global note across projects"
  ctxlog read   -global -shard="notes"
  ctxlog update -shard="auth-refactor" -line=2 -msg="JWT middleware validated in staging"
  ctxlog delete -shard="auth-refactor" -line=3
  ctxlog clear  -shard="auth-refactor"
  ctxlog install -type=claude
`)
}

func main() {
	if len(os.Args) < 2 || os.Args[1] == "--help" || os.Args[1] == "-h" || os.Args[1] == "help" {
		printUsage()
		if len(os.Args) < 2 {
			os.Exit(1)
		}
		return
	}

	switch os.Args[1] {
	case "version", "--version", "-version":
		fmt.Println("ctxlog " + buildVersion())
	case "append":
		cmdAppend(os.Args[2:])
	case "read":
		cmdRead(os.Args[2:])
	case "search":
		cmdSearch(os.Args[2:])
	case "list":
		cmdList(os.Args[2:])
	case "update":
		cmdUpdate(os.Args[2:])
	case "delete":
		cmdDelete(os.Args[2:])
	case "clear":
		cmdClear(os.Args[2:])
	case "install":
		cmdInstall(os.Args[2:])
	default:
		fatalf("unknown command: %q\nRun 'ctxlog --help' for usage.", os.Args[1])
	}
}

func cmdAppend(args []string) {
	shard, msg, _, agent, global := parseFlags("append", args, true, true, false, true)

	store, dir := getStore(global)
	err := store.Append(shard, memory.Entry{
		Agent: agent,
		Msg:   msg,
	})
	if err != nil {
		fatalf("append: %v", err)
	}

	fmt.Fprintf(os.Stderr, "ok: appended to %s\n", shardLabel(dir, shard))
}

func cmdRead(args []string) {
	fs := flag.NewFlagSet("read", flag.ExitOnError)
	shard := fs.String("shard", "", "shard name (required)")
	lines := fs.Int("lines", 10, "number of recent lines to return")
	global := fs.Bool("global", false, "use ~/.ctxlog/")
	fs.Parse(args)
	rejectExtraArgs("read", fs)

	if *shard == "" {
		fatalf("read: -shard is required")
	}
	if *lines < 1 {
		fatalf("read: -lines must be >= 1")
	}

	store, _ := getStore(*global)

	matches, err := store.ReadRecent(*shard, *lines)
	if err != nil {
		fatalf("read: %v", err)
	}

	printMatches(matches)
}

func cmdSearch(args []string) {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	shard := fs.String("shard", "", "shard name (required)")
	term := fs.String("term", "", "text to search for (required)")
	global := fs.Bool("global", false, "use ~/.ctxlog/")
	fs.Parse(args)
	rejectExtraArgs("search", fs)

	if *shard == "" {
		fatalf("search: -shard is required")
	}
	if *term == "" {
		fatalf("search: -term is required")
	}

	store, _ := getStore(*global)

	matches, err := store.Search(*shard, *term)
	if err != nil {
		fatalf("search: %v", err)
	}

	printMatches(matches)
}

func cmdList(args []string) {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	global := fs.Bool("global", false, "use ~/.ctxlog/")
	fs.Parse(args)
	rejectExtraArgs("list", fs)

	store, _ := getStore(*global)

	shards, err := store.List()
	if err != nil {
		fatalf("list: %v", err)
	}

	for _, info := range shards {
		data, _ := json.Marshal(info)
		fmt.Printf("%s\n", data)
	}
}

func printMatches(matches []memory.Match) {
	for _, m := range matches {
		data, _ := json.Marshal(m.Entry)
		fmt.Printf("%d: %s\n", m.Line, data)
	}
}

func cmdUpdate(args []string) {
	shard, msg, line, _, global := parseFlags("update", args, true, true, true, false)

	store, dir := getStore(global)
	if err := store.Update(shard, line, msg); err != nil {
		fatalf("update: %v", err)
	}

	fmt.Fprintf(os.Stderr, "ok: updated line %d in %s\n", line, shardLabel(dir, shard))
}

func cmdDelete(args []string) {
	shard, _, line, _, global := parseFlags("delete", args, true, false, true, false)

	store, dir := getStore(global)
	if err := store.Delete(shard, line); err != nil {
		fatalf("delete: %v", err)
	}

	fmt.Fprintf(os.Stderr, "ok: deleted line %d from %s\n", line, shardLabel(dir, shard))
}

func cmdClear(args []string) {
	shard, _, _, _, global := parseFlags("clear", args, true, false, false, false)

	store, dir := getStore(global)
	if err := store.Clear(shard); err != nil {
		fatalf("clear: %v", err)
	}

	fmt.Fprintf(os.Stderr, "ok: cleared %s\n", shardLabel(dir, shard))
}

var agents = map[string]struct {
	content  []byte
	checkDir string // directory that must exist (relative to $HOME)
	destDir  string // install destination (relative to $HOME)
}{
	"claude": {
		content:  claudeSkill,
		checkDir: ".claude",
		destDir:  filepath.Join(".claude", "skills", "ctxlog"),
	},
}

func cmdInstall(args []string) {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	agentType := fs.String("type", "", "agent type to install skill for (e.g. claude)")
	fs.Parse(args)
	rejectExtraArgs("install", fs)

	if *agentType == "" {
		supported := make([]string, 0, len(agents))
		for k := range agents {
			supported = append(supported, k)
		}
		fatalf("install: -type is required\nSupported: %v", supported)
	}

	agent, ok := agents[*agentType]
	if !ok {
		fatalf("install: unknown agent type %q", *agentType)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		fatalf("install: cannot determine home directory: %v", err)
	}

	checkPath := filepath.Join(home, agent.checkDir)
	if _, err := os.Stat(checkPath); os.IsNotExist(err) {
		fatalf("install: %s not found.\nPlease install %s first, then re-run this command.", checkPath, *agentType)
	}

	dir := filepath.Join(home, agent.destDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fatalf("install: mkdir: %v", err)
	}

	path := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(path, agent.content, 0o644); err != nil {
		fatalf("install: write: %v", err)
	}

	fmt.Printf("installed %s skill to %s\n", *agentType, path)
}

func parseFlags(cmd string, args []string, needShard, needMsg, needLine, needAgent bool) (shard, msg string, line int, agent string, global bool) {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	shardP := fs.String("shard", "", "")
	msgP := fs.String("msg", "", "")
	lineP := fs.Int("line", 0, "")
	agentP := fs.String("agent", "", "")
	globalP := fs.Bool("global", false, "")
	fs.Parse(args)
	rejectExtraArgs(cmd, fs)

	if needShard && *shardP == "" {
		fatalf("%s: -shard is required", cmd)
	}
	if needMsg && *msgP == "" {
		fatalf("%s: -msg is required", cmd)
	}
	if needLine && *lineP <= 0 {
		fatalf("%s: -line is required (must be >= 1)", cmd)
	}
	return *shardP, *msgP, *lineP, *agentP, *globalP
}

// rejectExtraArgs fails on leftover positional arguments. They usually mean an
// unquoted value, e.g. -msg=hello world, where "world" would be silently dropped.
func rejectExtraArgs(cmd string, fs *flag.FlagSet) {
	if fs.NArg() > 0 {
		fatalf("%s: unexpected argument %q (quote values that contain spaces)", cmd, fs.Arg(0))
	}
}

// shardLabel is the shard file path as shown in confirmation messages.
func shardLabel(dir, shard string) string {
	return dir + "/" + shard + ".jsonl"
}

// getStore returns the store to use and its directory as shown to the user.
func getStore(global bool) (*memory.Store, string) {
	// No Init here: Append creates the directory on first write, so read-only
	// commands do not leave an empty .ctxlog/ behind.
	home, homeErr := os.UserHomeDir()
	if global {
		if homeErr != nil {
			fatalf("home: %v", homeErr)
		}
		return memory.NewStore(home), "~/.ctxlog"
	}

	cwd, err := os.Getwd()
	if err != nil {
		fatalf("getwd: %v", err)
	}
	base := journalBase(cwd, home)
	if sameDir(base, cwd) {
		return memory.NewStore(base), ".ctxlog"
	}
	return memory.NewStore(base), filepath.Join(base, ".ctxlog")
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
