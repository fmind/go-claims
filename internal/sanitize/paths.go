package sanitize

import (
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

var barePathPlaceholders = map[string]struct{}{
	".":      {},
	"~":      {},
	"~/":     {},
	"<tmp>":  {},
	"<tmp>/": {},
}

// PathConfig configures PathScrubber replacement prefixes.
type PathConfig struct {
	RepoRoot string
	HomeDir  string
	TempDirs []string
}

type pathReplacement struct {
	prefix     string
	prefixRepl string
	bareRepl   string
}

// PathScrubber replaces repository, home, and temp absolute paths with portable placeholders.
// Methods are safe for concurrent use.
type PathScrubber struct {
	mu      sync.RWMutex
	seen    map[string]pathReplacement
	entries []pathReplacement
}

// NewPathScrubber constructs a deterministic longest-prefix PathScrubber.
func NewPathScrubber(cfg PathConfig) *PathScrubber {
	s := &PathScrubber{seen: make(map[string]pathReplacement)}
	if cfg.RepoRoot != "" {
		s.addLocked(cfg.RepoRoot, "", ".")
	}
	home := cfg.HomeDir
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	if home != "" {
		s.addLocked(home, "~/", "~")
	}
	for _, td := range cfg.TempDirs {
		if td != "" && td != "/" {
			s.addLocked(td, "<tmp>/", "<tmp>")
		}
	}
	if sysTmp := os.TempDir(); sysTmp != "" && sysTmp != "/" {
		s.addLocked(sysTmp, "<tmp>/", "<tmp>")
	}
	s.rebuildLocked()
	return s
}

// Clone returns an independent copy of s with all registered prefixes.
func (s *PathScrubber) Clone() *PathScrubber {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return &PathScrubber{
		seen:    maps.Clone(s.seen),
		entries: slices.Clone(s.entries),
	}
}

// AddTempDir registers an additional temporary directory prefix (such as t.TempDir()) thread-safely.
func (s *PathScrubber) AddTempDir(dir string) {
	if s == nil || dir == "" || dir == "/" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.addLocked(dir, "<tmp>/", "<tmp>") {
		s.rebuildLocked()
	}
}

func pathStringVariants(p string) []string {
	cleaned := strings.TrimRight(filepath.Clean(p), `/\`)
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return nil
	}
	out := []string{cleaned}
	slashed := filepath.ToSlash(cleaned)
	if slashed != cleaned {
		out = append(out, slashed)
	}
	if strings.Contains(cleaned, `\`) {
		doubled := strings.ReplaceAll(cleaned, `\`, `\\`)
		if !slices.Contains(out, doubled) {
			out = append(out, doubled)
		}
	}
	return out
}

func isPathWordChar(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == '.' || b == '_' || b == '-'
}

// Scrub replaces configured absolute path prefixes with portable placeholders.
func (s *PathScrubber) Scrub(text string) string {
	if s == nil || text == "" {
		return text
	}
	s.mu.RLock()
	entries := s.entries
	s.mu.RUnlock()
	if len(entries) == 0 {
		return text
	}
	var out strings.Builder
	for i := 0; i < len(text); {
		if i == 0 || !isPathWordChar(text[i-1]) {
			if repl, consumed, ok := matchPrefixAt(text[i:], entries); ok {
				out.WriteString(repl)
				i += consumed
				continue
			}
		}
		out.WriteByte(text[i])
		i++
	}
	return out.String()
}

func (s *PathScrubber) addLocked(raw, prefixRepl, bareRepl string) bool {
	added := false
	insert := func(candidate string) {
		for _, v := range pathStringVariants(candidate) {
			if _, ok := s.seen[v]; !ok {
				s.seen[v] = pathReplacement{prefix: v, prefixRepl: prefixRepl, bareRepl: bareRepl}
				added = true
			}
		}
	}
	insert(raw)
	if resolved, err := filepath.EvalSymlinks(raw); err == nil && resolved != raw {
		insert(resolved)
	}
	return added
}

func (s *PathScrubber) rebuildLocked() {
	entries := slices.Collect(maps.Values(s.seen))
	slices.SortFunc(entries, func(a, b pathReplacement) int {
		if c := cmp.Compare(len(b.prefix), len(a.prefix)); c != 0 {
			return c
		}
		return cmp.Compare(a.prefix, b.prefix)
	})
	s.entries = entries
}

func matchPrefixAt(rest string, entries []pathReplacement) (repl string, consumed int, ok bool) {
	for _, e := range entries {
		if !strings.HasPrefix(rest, e.prefix) {
			continue
		}
		after := len(e.prefix)
		if after == len(rest) {
			return e.bareRepl, after, true
		}
		if strings.HasPrefix(rest[after:], `\\`) {
			return e.prefixRepl, after + 2, true
		}
		next := rest[after]
		if next == '/' || next == '\\' {
			return e.prefixRepl, after + 1, true
		}
		if !isPathWordChar(next) {
			return e.bareRepl, after, true
		}
	}
	return "", 0, false
}
