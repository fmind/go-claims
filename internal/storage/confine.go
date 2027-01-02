// Package storage provides os.Root-confined atomic writes, ownership pruning, and drift checking.
package storage

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/fmind/go-claims/internal/sanitize"
)

const (
	ContextMDRel      = "CONTEXT.md"
	DiagramsSubdir    = "diagrams"
	DiagramsJSONRel   = "json/diagrams.json"
	DiagramsJSONBase  = "diagrams.json"
	IndexMDRel        = "README.md"
	IndexJSONRel      = "json/index.json"
	IndexJSONBase     = "index.json"
	JSONSubdir        = "json"
	RequirementsMDRel = "diagrams/requirements.md"
	MaxDiffLines      = 40
	MaxIndexJSONBytes = 1 << 20 // 1 MiB
)

var generatedFileRe = regexp.MustCompile(`^(?:README\.md|diagrams/[a-z0-9]+(?:-[a-z0-9]+)*\.md|json/index\.json|json/diagrams\.json|[a-z0-9]+(?:-[a-z0-9]+)*\.md|json/[a-z0-9]+(?:-[a-z0-9]+)*\.json)$`)

// ConfineSubdir validates rawDir is a strict, non-symlink subdirectory inside repoRoot.
// Returns the clean slash-separated relative path beneath repoRoot.
func ConfineSubdir(repoRoot, rawDir string) (string, error) {
	root, relSlash, err := openConfinedRoot(repoRoot, rawDir)
	if err != nil {
		return "", err
	}
	_ = root.Close()
	return relSlash, nil
}

func openConfinedRoot(repoRoot, rawDir string) (*os.Root, string, error) {
	if strings.TrimSpace(rawDir) == "" || strings.ContainsRune(rawDir, '\x00') {
		return nil, "", errors.New("claims directory must be a non-empty valid path")
	}
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, "", fmt.Errorf("resolve repo root: %w", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, "", fmt.Errorf("evaluate repo root symlinks: %w", err)
	}

	var absTarget string
	if filepath.IsAbs(rawDir) {
		cleaned := filepath.Clean(rawDir)
		switch {
		case isRelWithin(resolvedRoot, cleaned):
			absTarget = cleaned
		case isRelWithin(absRoot, cleaned):
			rel, relErr := filepath.Rel(absRoot, cleaned)
			if relErr != nil {
				return nil, "", fmt.Errorf("compute relative claims path: %w", relErr)
			}
			absTarget = filepath.Join(resolvedRoot, rel)
		default:
			return nil, "", fmt.Errorf("claims directory %q escapes repo root %q", rawDir, resolvedRoot)
		}
	} else {
		absTarget = filepath.Clean(filepath.Join(resolvedRoot, rawDir))
	}

	rel, err := filepath.Rel(resolvedRoot, absTarget)
	if err != nil {
		return nil, "", fmt.Errorf("compute relative claims path: %w", err)
	}
	relSlash := filepath.ToSlash(filepath.Clean(rel))
	if relSlash == "." || relSlash == ".." || strings.HasPrefix(relSlash, "../") || filepath.IsAbs(rel) {
		return nil, "", fmt.Errorf("claims directory must be a strict subdirectory inside repo root %q, got %q", resolvedRoot, rawDir)
	}

	root, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return nil, "", fmt.Errorf("open repo root %q: %w", resolvedRoot, err)
	}
	if err := rejectSymlinkChain(root, relSlash); err != nil {
		_ = root.Close()
		return nil, "", err
	}
	return root, relSlash, nil
}

func isRelWithin(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func rejectSymlinkChain(root *os.Root, relSlash string) error {
	parts := strings.Split(relSlash, "/")
	cur := ""
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("invalid path component %q in %q", part, relSlash)
		}
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		info, err := root.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return fmt.Errorf("stat %q inside repo root: %w", cur, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("claims directory must not traverse symlink %q", cur)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return fmt.Errorf("claims directory traverses non-directory %q", cur)
		}
		if i == len(parts)-1 && !info.IsDir() {
			return fmt.Errorf("claims directory path %q is not a directory", cur)
		}
	}
	return nil
}

const maxContextMDBytes = 64 << 10

// HasContextFile reports whether <claimsRelDir>/CONTEXT.md exists as a regular non-symlink file.
func HasContextFile(repoRoot, claimsRelDir string) bool {
	hasContext, _ := ReadContextSummary(repoRoot, claimsRelDir)
	return hasContext
}

// ReadContextSummary checks whether <claimsRelDir>/CONTEXT.md exists as a regular non-symlink file
// and extracts its sanitized first prose paragraph (up to 240 bytes) for claims/README.md.
func ReadContextSummary(repoRoot, claimsRelDir string) (hasContext bool, summary string) {
	root, rel, err := openConfinedRoot(repoRoot, claimsRelDir)
	if err != nil {
		return false, ""
	}
	defer func() { _ = root.Close() }()
	claimsRoot, err := openClaimsRoot(root, rel)
	if err != nil {
		return false, ""
	}
	defer func() { _ = claimsRoot.Close() }()
	exists, raw, err := readRegularBytesNoFollow(claimsRoot, ContextMDRel, maxContextMDBytes)
	if err != nil || !exists {
		return false, ""
	}
	if raw == nil {
		return true, ""
	}
	return true, extractContextLeadParagraph(string(raw))
}

func extractContextLeadParagraph(md string) string {
	stripped := sanitize.StripHTMLComments(sanitize.StripUnsafeUnicode(md, true))
	var para []string
	skippedH1 := false
	for line := range strings.SplitSeq(stripped, "\n") {
		trimmed := strings.TrimSpace(line)
		if len(para) == 0 {
			if trimmed == "" {
				continue
			}
			if !skippedH1 && strings.HasPrefix(trimmed, "# ") {
				skippedH1 = true
				continue
			}
			if isMarkdownBlockOpener(trimmed) {
				return ""
			}
			para = append(para, trimmed)
			continue
		}
		if trimmed == "" || isMarkdownBlockOpener(trimmed) {
			break
		}
		para = append(para, trimmed)
	}
	if len(para) == 0 {
		return ""
	}
	return sanitize.SanitizeSingleLine(stripInlineMarkdownLinks(strings.Join(para, " ")), nil, 240, nil)
}

// stripInlineMarkdownLinks replaces inline Markdown links ([label](target)) outside backtick
// spans with their plain label so CONTEXT.md lead summaries render cleanly without escaped brackets.
func stripInlineMarkdownLinks(s string) string {
	if !strings.Contains(s, "](") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inCode := false
	for i := 0; i < len(s); {
		if s[i] == '`' {
			inCode = !inCode
			b.WriteByte(s[i])
			i++
			continue
		}
		if !inCode && s[i] == '[' {
			if mid := strings.Index(s[i+1:], "]("); mid > 0 {
				label := s[i+1 : i+1+mid]
				if !strings.ContainsAny(label, "[]") {
					targetStart := i + 1 + mid + 2
					if closeParen := strings.IndexByte(s[targetStart:], ')'); closeParen > 0 {
						b.WriteString(label)
						i = targetStart + closeParen + 1
						continue
					}
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isMarkdownBlockOpener(trimmed string) bool {
	if strings.HasPrefix(trimmed, "#") ||
		strings.HasPrefix(trimmed, ">") ||
		strings.HasPrefix(trimmed, "```") ||
		strings.HasPrefix(trimmed, "~~~") ||
		strings.HasPrefix(trimmed, "|") ||
		strings.HasPrefix(trimmed, "- ") ||
		strings.HasPrefix(trimmed, "* ") ||
		strings.HasPrefix(trimmed, "+ ") ||
		strings.HasPrefix(trimmed, "---") ||
		strings.HasPrefix(trimmed, "***") ||
		strings.HasPrefix(trimmed, "___") {
		return true
	}
	// Reject ordered list items like "1. item" or "1) item".
	i := 0
	for i < len(trimmed) && trimmed[i] >= '0' && trimmed[i] <= '9' {
		i++
	}
	return i > 0 && i+1 < len(trimmed) && (trimmed[i] == '.' || trimmed[i] == ')') && (trimmed[i+1] == ' ' || trimmed[i+1] == '\t')
}

func openClaimsRoot(repoRootHandle *os.Root, relDir string) (*os.Root, error) {
	parts := strings.Split(relDir, "/")
	cur := repoRootHandle
	closeCur := false
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			if closeCur {
				_ = cur.Close()
			}
			return nil, fmt.Errorf("invalid path component %q in %q", part, relDir)
		}
		info, err := cur.Lstat(part)
		if err != nil {
			if closeCur {
				_ = cur.Close()
			}
			return nil, fmt.Errorf("lstat claims dir %q: %w", relDir, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			if closeCur {
				_ = cur.Close()
			}
			return nil, fmt.Errorf("claims directory %q must be a regular directory", relDir)
		}
		next, err := cur.OpenRoot(part)
		if closeCur {
			_ = cur.Close()
		}
		if err != nil {
			return nil, fmt.Errorf("open claims dir %q: %w", relDir, err)
		}
		postInfo, err := next.Stat(".")
		if err != nil {
			_ = next.Close()
			return nil, fmt.Errorf("stat opened claims dir %q: %w", relDir, err)
		}
		if !postInfo.IsDir() || !os.SameFile(info, postInfo) {
			_ = next.Close()
			return nil, fmt.Errorf("refusing claims dir %q changed during open", relDir)
		}
		cur = next
		closeCur = true
	}
	return cur, nil
}

func openSubdirRoot(claimsRoot *os.Root, subdir string) (*os.Root, bool, error) {
	info, err := claimsRoot.Lstat(subdir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("stat %q: %w", subdir, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
		return nil, false, fmt.Errorf("refusing to traverse symlink or non-directory %q", subdir)
	}
	subRoot, err := claimsRoot.OpenRoot(subdir)
	if err != nil {
		return nil, false, fmt.Errorf("open %q directory: %w", subdir, err)
	}
	postInfo, err := subRoot.Stat(".")
	if err != nil {
		_ = subRoot.Close()
		return nil, false, fmt.Errorf("stat opened %q directory: %w", subdir, err)
	}
	if !postInfo.IsDir() || !os.SameFile(info, postInfo) {
		_ = subRoot.Close()
		return nil, false, fmt.Errorf("refusing %q directory changed during open", subdir)
	}
	return subRoot, true, nil
}

func ensureSubdirRoot(claimsRoot *os.Root, subdir string) (*os.Root, error) {
	if sr, exists, err := openSubdirRoot(claimsRoot, subdir); err != nil {
		return nil, err
	} else if exists {
		return sr, nil
	}
	if err := claimsRoot.Mkdir(subdir, 0o755); err != nil {
		return nil, fmt.Errorf("create %s directory: %w", subdir, err)
	}
	sr, exists, err := openSubdirRoot(claimsRoot, subdir)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("created %s directory missing on reopen", subdir)
	}
	return sr, nil
}

func openJSONRoot(claimsRoot *os.Root) (*os.Root, bool, error) {
	return openSubdirRoot(claimsRoot, JSONSubdir)
}

func ensureJSONRoot(claimsRoot *os.Root) (*os.Root, error) {
	return ensureSubdirRoot(claimsRoot, JSONSubdir)
}

func openDiagramsRoot(claimsRoot *os.Root) (*os.Root, bool, error) {
	return openSubdirRoot(claimsRoot, DiagramsSubdir)
}

func ensureDiagramsRoot(claimsRoot *os.Root) (*os.Root, error) {
	return ensureSubdirRoot(claimsRoot, DiagramsSubdir)
}

func validateGeneratedFilename(name string, seenFolded map[string]struct{}) error {
	if !generatedFileRe.MatchString(name) {
		return fmt.Errorf("invalid generated claims filename %q", name)
	}
	base := path.Base(name)
	if len(base) > sanitize.MaxGeneratedBaseLen {
		return fmt.Errorf("generated claims filename %q exceeds %d bytes", name, sanitize.MaxGeneratedBaseLen)
	}
	stem := strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
	if sanitize.IsReservedSlug(stem) && name != IndexMDRel && name != IndexJSONRel && name != DiagramsJSONRel && name != RequirementsMDRel {
		return fmt.Errorf("reserved claims filename %q", name)
	}
	folded := strings.ToLower(name)
	if _, dup := seenFolded[folded]; dup {
		return fmt.Errorf("case-colliding claims filename %q", name)
	}
	seenFolded[folded] = struct{}{}
	return nil
}

func readRegularBytesNoFollow(root *os.Root, rel string, maxBytes int64) (exists bool, data []byte, err error) {
	info, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, fmt.Errorf("lstat %q: %w", rel, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return true, nil, fmt.Errorf("refusing to read non-regular or symlinked file %q", rel)
	}
	if info.Size() > maxBytes {
		return true, nil, nil
	}
	f, err := root.Open(rel)
	if err != nil {
		return false, nil, fmt.Errorf("open %q: %w", rel, err)
	}
	defer func() { _ = f.Close() }()

	postInfo, err := f.Stat()
	if err != nil {
		return true, nil, fmt.Errorf("fstat %q: %w", rel, err)
	}
	if !postInfo.Mode().IsRegular() || !os.SameFile(info, postInfo) {
		return true, nil, fmt.Errorf("refusing to read non-regular or replaced file %q", rel)
	}
	limited, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return true, nil, fmt.Errorf("read %q: %w", rel, err)
	}
	if int64(len(limited)) > maxBytes {
		return true, nil, nil
	}
	return true, limited, nil
}
