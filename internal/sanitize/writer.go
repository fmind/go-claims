package sanitize

import (
	"bytes"
	"io"
	"strings"
	"sync"
)

const (
	maxOutputLineBuf    = 8192
	maxPendingDSNWindow = maxOutputLineBuf
	minOutputOverlap    = 256
)

// ScrubbingWriter wraps an io.Writer and scrubs paths, DSN credentials, and harvested secrets
// across write and buffer-overflow chunk boundaries.
type ScrubbingWriter struct {
	mu        sync.Mutex
	w         io.Writer
	scrubber  *PathScrubber
	secretsFn func() map[string]struct{}
	buf       []byte
	inLongDSN bool
}

// NewScrubbingWriter returns a ScrubbingWriter that writes scrubbed output to w.
func NewScrubbingWriter(w io.Writer, scrubber *PathScrubber, secretsFn func() map[string]struct{}) *ScrubbingWriter {
	return &ScrubbingWriter{
		w:         w,
		scrubber:  scrubber,
		secretsFn: secretsFn,
	}
}

// Write buffers partial lines and flushes scrubbed output while keeping straddling matches intact.
func (s *ScrubbingWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	origLen := len(p)
	if s.inLongDSN {
		idx := bytes.IndexFunc(p, isDSNUserinfoTerminator)
		if idx < 0 {
			return origLen, nil
		}
		s.inLongDSN = false
		p = p[idx:]
	}
	s.buf = append(s.buf, p...)
	if idx := bytes.LastIndexByte(s.buf, '\n'); idx >= 0 {
		chunk := string(s.buf[:idx+1])
		s.buf = append(s.buf[:0], s.buf[idx+1:]...)
		if err := s.flushChunkLocked(chunk); err != nil {
			return 0, err
		}
	}
	overlap := s.overlapLen()
	if len(s.buf) > max(maxOutputLineBuf, overlap*2) {
		return s.flushOverflowLocked(origLen, overlap)
	}
	return origLen, nil
}

// Flush writes any remaining buffered bytes after scrubbing.
func (s *ScrubbingWriter) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.buf) == 0 {
		return
	}
	chunk := string(s.buf)
	s.buf = s.buf[:0]
	_ = s.flushChunkLocked(chunk)
}

func (s *ScrubbingWriter) secrets() map[string]struct{} {
	if s.secretsFn == nil {
		return nil
	}
	return s.secretsFn()
}

func (s *ScrubbingWriter) flushOverflowLocked(origLen, overlap int) (int, error) {
	// Scrub complete matches on the full buffer before splitting so secrets, DSNs,
	// and paths straddling the cut boundary never leak across adjacent chunks.
	scrubbed := ScrubTextMultilineComplete(string(s.buf), s.scrubber, s.secrets())
	if len(scrubbed) <= overlap {
		s.buf = append(s.buf[:0], scrubbed...)
		return origLen, nil
	}
	cut := len(ClipUTF8(scrubbed, len(scrubbed)-overlap))
	if schemeStart, sep, pending := findPendingDSN(scrubbed, cut); pending {
		if len(scrubbed)-schemeStart > maxPendingDSNWindow {
			if _, err := io.WriteString(s.w, scrubbed[:sep+3]+RedactedPlaceholder); err != nil {
				return 0, err
			}
			s.buf = s.buf[:0]
			s.inLongDSN = true
			return origLen, nil
		}
		cut = schemeStart
	}
	if cut <= 0 {
		s.buf = append(s.buf[:0], scrubbed...)
		return origLen, nil
	}
	if _, err := io.WriteString(s.w, scrubbed[:cut]); err != nil {
		return 0, err
	}
	s.buf = append(s.buf[:0], scrubbed[cut:]...)
	return origLen, nil
}

func (s *ScrubbingWriter) overlapLen() int {
	overlap := max(minOutputOverlap, s.scrubber.MaxPrefixLen())
	for sec := range s.secrets() {
		overlap = max(overlap, len(sec))
	}
	return overlap
}

func (s *ScrubbingWriter) flushChunkLocked(chunk string) error {
	if chunk == "" {
		return nil
	}
	_, err := io.WriteString(s.w, ScrubTextMultiline(chunk, s.scrubber, s.secrets()))
	return err
}

func isDSNUserinfoTerminator(r rune) bool {
	switch r {
	case '@', ' ', '\t', '\r', '\n', '/', '?', '#', '"', '\'', '<', '>', '\\', '`':
		return true
	default:
		return false
	}
}

func isASCIISchemeLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIISchemeChar(b byte) bool {
	return isASCIISchemeLetter(b) || (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

func findPendingDSN(scrubbed string, cut int) (schemeStart, sep int, ok bool) {
	searchEnd := len(scrubbed)
	for searchEnd > 0 {
		idx := strings.LastIndex(scrubbed[:searchEnd], "://")
		if idx <= 0 {
			return 0, 0, false
		}
		start := idx
		for start > 0 && isASCIISchemeChar(scrubbed[start-1]) {
			start--
		}
		for start < idx && !isASCIISchemeLetter(scrubbed[start]) {
			start++
		}
		if start == idx || start >= cut {
			searchEnd = idx
			continue
		}
		if idx+3 < len(scrubbed) && strings.IndexFunc(scrubbed[idx+3:], isDSNUserinfoTerminator) != -1 {
			searchEnd = idx
			continue
		}
		return start, idx, true
	}
	return 0, 0, false
}
