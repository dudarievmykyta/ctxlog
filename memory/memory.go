// Package memory implements sharded JSONL storage with CRUD operations
// and BSD flock for cross-process safety.
package memory

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Entry is a single JSONL record.
type Entry struct {
	Ts    int64  `json:"ts"`
	Agent string `json:"agent"`
	Msg   string `json:"msg"`
}

// Store manages the on-disk .ctxlog directory.
type Store struct {
	basePath string
}

// NewStore creates a Store rooted at basePath/.ctxlog.
func NewStore(basePath string) *Store {
	return &Store{basePath: filepath.Join(basePath, ".ctxlog")}
}

// Init ensures the base .ctxlog directory exists.
func (s *Store) Init() error {
	return os.MkdirAll(s.basePath, 0o755)
}

func (s *Store) shardPath(shard string) (string, error) {
	path := filepath.Join(s.basePath, shard+".jsonl")
	if !strings.HasPrefix(path, s.basePath+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid shard name %q: escapes storage directory", shard)
	}
	return path, nil
}

// Append writes a single Entry to the named shard.
func (s *Store) Append(shard string, e Entry) error {
	if e.Ts == 0 {
		e.Ts = time.Now().Unix()
	}

	path, err := s.shardPath(shard)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir shard dir: %w", err)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open shard: %w", err)
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("flock: %w", err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)

	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	data = append(data, '\n')

	// If the file does not end with a newline (hand edit, interrupted write),
	// start on a new line so the entry is not glued onto the last one.
	unterminated, err := lacksTrailingNewline(f)
	if err != nil {
		return err
	}
	if unterminated {
		data = append([]byte{'\n'}, data...)
	}

	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

// Match is an Entry paired with its 1-based line number in the shard file.
// Line numbers count every non-empty line, matching Update and Delete indexing.
type Match struct {
	Line  int
	Entry Entry
}

// readMatches returns all parseable entries with their line numbers.
// Returns an empty slice if the shard does not exist.
func (s *Store) readMatches(shard string) ([]Match, error) {
	path, err := s.shardPath(shard)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Match{}, nil
		}
		return nil, fmt.Errorf("open shard: %w", err)
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		return nil, fmt.Errorf("flock: %w", err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)

	lines, err := scanLines(f)
	if err != nil {
		return nil, err
	}
	var matches []Match
	for i, b := range lines {
		var e Entry
		if err := json.Unmarshal(b, &e); err != nil {
			continue
		}
		matches = append(matches, Match{Line: i + 1, Entry: e})
	}
	return matches, nil
}

// ReadAll returns all entries from the named shard.
// Returns an empty slice if the shard does not exist.
func (s *Store) ReadAll(shard string) ([]Entry, error) {
	matches, err := s.readMatches(shard)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, len(matches))
	for i, m := range matches {
		entries[i] = m.Entry
	}
	return entries, nil
}

// ReadRecent returns the last maxLines entries from the named shard,
// each with its line number in the shard file.
func (s *Store) ReadRecent(shard string, maxLines int) ([]Match, error) {
	all, err := s.readMatches(shard)
	if err != nil {
		return nil, err
	}
	if len(all) <= maxLines {
		return all, nil
	}
	return all[len(all)-maxLines:], nil
}

// Search returns entries whose msg contains term (case-insensitive),
// each with its line number in the shard file.
func (s *Store) Search(shard, term string) ([]Match, error) {
	all, err := s.readMatches(shard)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(term)
	var matches []Match
	for _, m := range all {
		if strings.Contains(strings.ToLower(m.Entry.Msg), needle) {
			matches = append(matches, m)
		}
	}
	return matches, nil
}

// ShardInfo summarizes a shard.
type ShardInfo struct {
	Shard   string `json:"shard"`
	Entries int    `json:"entries"`
	LastTs  int64  `json:"last_ts"`
}

// List returns all shards, nested ones included, most recently updated first.
// Returns an empty slice if the storage directory does not exist.
func (s *Store) List() ([]ShardInfo, error) {
	var shards []ShardInfo
	err := filepath.WalkDir(s.basePath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == s.basePath && os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".jsonl" {
			return nil
		}
		rel, err := filepath.Rel(s.basePath, path)
		if err != nil {
			return err
		}
		info := ShardInfo{Shard: strings.TrimSuffix(rel, ".jsonl")}
		matches, err := s.readMatches(info.Shard)
		if err != nil {
			return fmt.Errorf("shard %q: %w", info.Shard, err)
		}
		info.Entries = len(matches)
		// Update refreshes ts in place, so the newest entry may not be the last.
		for _, m := range matches {
			info.LastTs = max(info.LastTs, m.Entry.Ts)
		}
		shards = append(shards, info)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list shards: %w", err)
	}
	slices.SortFunc(shards, func(a, b ShardInfo) int {
		return cmp.Or(cmp.Compare(b.LastTs, a.LastTs), cmp.Compare(a.Shard, b.Shard))
	})
	return shards, nil
}

// Delete removes the entry at the given 1-based line index from the shard.
func (s *Store) Delete(shard string, lineIndex int) error {
	path, err := s.shardPath(shard)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open shard: %w", err)
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("flock: %w", err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)

	lines, err := readLines(f)
	if err != nil {
		return err
	}

	idx := lineIndex - 1
	if idx < 0 || idx >= len(lines) {
		return fmt.Errorf("line %d out of range (1-%d)", lineIndex, len(lines))
	}

	lines = append(lines[:idx], lines[idx+1:]...)
	return truncateAndWrite(f, lines)
}

// Update replaces the msg (and refreshes ts) of the entry at the given 1-based line index.
func (s *Store) Update(shard string, lineIndex int, newMsg string) error {
	path, err := s.shardPath(shard)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open shard: %w", err)
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("flock: %w", err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)

	lines, err := readLines(f)
	if err != nil {
		return err
	}

	idx := lineIndex - 1
	if idx < 0 || idx >= len(lines) {
		return fmt.Errorf("line %d out of range (1-%d)", lineIndex, len(lines))
	}

	var e Entry
	if err := json.Unmarshal(lines[idx], &e); err != nil {
		return fmt.Errorf("parse line %d: %w", lineIndex, err)
	}

	e.Msg = newMsg
	e.Ts = time.Now().Unix()

	updated, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	lines[idx] = updated
	return truncateAndWrite(f, lines)
}

// Clear removes the entire shard file.
func (s *Store) Clear(shard string) error {
	path, err := s.shardPath(shard)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove shard: %w", err)
	}
	return nil
}

func lacksTrailingNewline(f *os.File) (bool, error) {
	fi, err := f.Stat()
	if err != nil {
		return false, fmt.Errorf("stat: %w", err)
	}
	if fi.Size() == 0 {
		return false, nil
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, fi.Size()-1); err != nil {
		return false, fmt.Errorf("read last byte: %w", err)
	}
	return last[0] != '\n', nil
}

func readLines(f *os.File) ([][]byte, error) {
	if _, err := f.Seek(0, 0); err != nil {
		return nil, fmt.Errorf("seek: %w", err)
	}
	return scanLines(f)
}

// scanLines returns all non-empty lines. Unlike bufio.Scanner it has no
// per-line size limit, so one long entry cannot make a shard unreadable.
func scanLines(r io.Reader) ([][]byte, error) {
	var lines [][]byte
	br := bufio.NewReader(r)
	for {
		b, err := br.ReadBytes('\n')
		if b = bytes.TrimRight(b, "\r\n"); len(b) > 0 {
			lines = append(lines, b)
		}
		if err == io.EOF {
			return lines, nil
		}
		if err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
	}
}

func truncateAndWrite(f *os.File, lines [][]byte) error {
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("truncate: %w", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		return fmt.Errorf("seek: %w", err)
	}
	for _, line := range lines {
		line = append(line, '\n')
		if _, err := f.Write(line); err != nil {
			return fmt.Errorf("write: %w", err)
		}
	}
	return nil
}
