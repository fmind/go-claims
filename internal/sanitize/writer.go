package sanitize

import (
	"bytes"
	"io"
	"net/url"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	maxOutputLineBuf    = 8192
	maxPendingDSNWindow = maxOutputLineBuf
	minOutputOverlap    = 256
)

// ScrubbingWriter wraps an io.Writer and scrubs paths, DSN credentials, URL query/fragment
// parameters, and harvested secrets across write and buffer-overflow chunk boundaries.
type ScrubbingWriter struct {
	mu             sync.Mutex
	w              io.Writer
	scrubber       *PathScrubber
	secretsFn      func() map[string]struct{}
	buf            []byte
	inLongDSN      bool
	inActiveURL    bool
	inURLQuery     bool
	inLongQueryVal bool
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
		term := p[idx]
		if !isURLTokenTerminator(rune(term)) {
			s.inActiveURL = true
			s.inURLQuery = term == '?' || term == '#'
		}
		p = p[idx:]
	}
	if s.inLongQueryVal {
		idx := bytes.IndexFunc(p, isQueryValueTerminator)
		if idx < 0 {
			return origLen, nil
		}
		s.inLongQueryVal = false
		if isURLTokenTerminator(rune(p[idx])) {
			s.inActiveURL = false
			s.inURLQuery = false
		}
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

func (s *ScrubbingWriter) scrubBufferWithURLState(raw string, complete bool) (scrubbed string, endInURL, endInQuery bool) {
	text := raw
	if s.inActiveURL {
		text, endInURL, endInQuery = scrubActiveURLContinuation(text, s.inURLQuery)
	} else {
		endInURL, endInQuery = trailingURLState(text)
	}
	if complete {
		return ScrubTextMultilineComplete(text, s.scrubber, s.secrets()), endInURL, endInQuery
	}
	return ScrubTextMultiline(text, s.scrubber, s.secrets()), endInURL, endInQuery
}

func (s *ScrubbingWriter) flushOverflowLocked(origLen, overlap int) (int, error) {
	// Scrub complete matches on the full buffer before splitting so secrets, DSNs,
	// URL query/fragment credentials, and paths straddling the cut boundary never leak.
	scrubbed, _, _ := s.scrubBufferWithURLState(string(s.buf), true)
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
			s.inActiveURL = false
			s.inURLQuery = false
			return origLen, nil
		}
		cut = schemeStart
	}

	prefixInURL, prefixInQuery := s.urlStateAt(scrubbed[:cut])
	if prefixInURL && prefixInQuery {
		if paramStart, eqIdx, sensitive := findPendingQueryParam(scrubbed, cut, s.inActiveURL && s.inURLQuery); paramStart >= 0 {
			if len(scrubbed)-paramStart > maxPendingDSNWindow {
				if sensitive && eqIdx >= 0 && eqIdx < len(scrubbed) {
					if _, err := io.WriteString(s.w, scrubbed[:eqIdx+1]+RedactedPlaceholder); err != nil {
						return 0, err
					}
					s.buf = s.buf[:0]
					s.inActiveURL = true
					s.inURLQuery = true
					s.inLongQueryVal = true
					return origLen, nil
				}
			} else if paramStart > 0 && paramStart < cut {
				cut = paramStart
				prefixInURL, prefixInQuery = s.urlStateAt(scrubbed[:cut])
			}
		}
	}

	if cut <= 0 {
		s.buf = append(s.buf[:0], scrubbed...)
		return origLen, nil
	}
	if _, err := io.WriteString(s.w, scrubbed[:cut]); err != nil {
		return 0, err
	}
	s.inActiveURL = prefixInURL
	s.inURLQuery = prefixInQuery
	s.buf = append(s.buf[:0], scrubbed[cut:]...)
	return origLen, nil
}

func (s *ScrubbingWriter) urlStateAt(prefix string) (inURL, inQuery bool) {
	if s.inActiveURL {
		endIdx := indexURLTokenTerminator(prefix)
		if endIdx < 0 {
			return true, s.inURLQuery || strings.ContainsAny(prefix, "?#")
		}
		return trailingURLState(prefix[endIdx:])
	}
	return trailingURLState(prefix)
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
	scrubbed, endInURL, endInQuery := s.scrubBufferWithURLState(chunk, false)
	s.inActiveURL = endInURL
	s.inURLQuery = endInQuery
	_, err := io.WriteString(s.w, scrubbed)
	return err
}

func isURLTokenTerminator(r rune) bool {
	return unicode.IsSpace(r) || r == '"' || r == '\'' || r == '<' || r == '>' || r == '`'
}

func isQueryValueTerminator(r rune) bool {
	return r == '&' || r == ';' || r == '#' || isURLTokenTerminator(r)
}

func isDSNUserinfoTerminator(r rune) bool {
	switch r {
	case '@', ' ', '\t', '\r', '\n', '/', '?', '#', '"', '<', '>', '\\', '`':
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

const tmpPlaceholder = "<tmp>"

func indexURLTokenTerminator(s string) int {
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], tmpPlaceholder) {
			i += len(tmpPlaceholder)
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if isURLTokenTerminator(r) {
			return i
		}
		i += sz
	}
	return -1
}

func lastIndexURLTokenTerminator(s string) int {
	last := -1
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], tmpPlaceholder) {
			i += len(tmpPlaceholder)
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if isURLTokenTerminator(r) {
			last = i
		}
		i += sz
	}
	return last
}

func indexQueryValueTerminator(s string) int {
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], tmpPlaceholder) {
			i += len(tmpPlaceholder)
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if isQueryValueTerminator(r) {
			return i
		}
		i += sz
	}
	return -1
}

func trailingURLState(text string) (inURL, inQuery bool) {
	idx := strings.LastIndex(text, "://")
	if idx <= 0 {
		return false, false
	}
	start := idx
	for start > 0 && isASCIISchemeChar(text[start-1]) {
		start--
	}
	for start < idx && !isASCIISchemeLetter(text[start]) {
		start++
	}
	if start == idx {
		return false, false
	}
	rest := text[idx+3:]
	if indexURLTokenTerminator(rest) >= 0 {
		return false, false
	}
	return true, strings.ContainsAny(rest, "?#")
}

func scrubQueryAndFragments(raw string) string {
	if raw == "" || !strings.Contains(raw, "=") {
		return raw
	}
	if !strings.Contains(raw, "#") {
		return scrubURLQueryString(raw)
	}
	parts := strings.Split(raw, "#")
	changed := false
	for i, part := range parts {
		if part == "" || !strings.Contains(part, "=") {
			continue
		}
		scrubbed := scrubURLQueryString(part)
		if scrubbed != part {
			parts[i] = scrubbed
			changed = true
		}
	}
	if !changed {
		return raw
	}
	return strings.Join(parts, "#")
}

func scrubActiveURLContinuation(text string, inQuery bool) (out string, endInURL, endInQuery bool) {
	endIdx := indexURLTokenTerminator(text)
	cont := text
	rest := ""
	if endIdx >= 0 {
		cont = text[:endIdx]
		rest = text[endIdx:]
	}
	urlPart, tail := splitURLTrailingPunct(cont)
	scrubbedCont := cont
	contInQuery := inQuery
	if inQuery {
		if sq := scrubQueryAndFragments(urlPart); sq != urlPart {
			scrubbedCont = sq + tail
		}
	} else if qIdx := strings.IndexAny(urlPart, "?#"); qIdx >= 0 {
		contInQuery = true
		prefix := urlPart[:qIdx+1]
		after := urlPart[qIdx+1:]
		if sq := scrubQueryAndFragments(after); sq != after {
			scrubbedCont = prefix + sq + tail
		}
	}
	if endIdx < 0 {
		return scrubbedCont, true, contInQuery
	}
	nextURL, nextQuery := trailingURLState(rest)
	return scrubbedCont + rest, nextURL, nextQuery
}

func findPendingQueryParam(scrubbed string, cut int, startedInQuery bool) (paramStart, eqIdx int, sensitive bool) {
	if cut <= 0 || cut > len(scrubbed) {
		return -1, -1, false
	}
	searchStart := 0
	if !startedInQuery {
		if idx := strings.LastIndex(scrubbed[:cut], "://"); idx >= 0 {
			searchStart = idx + 3
		}
	}
	if term := lastIndexURLTokenTerminator(scrubbed[searchStart:cut]); term >= 0 {
		searchStart += term + 1
	}
	delim := strings.LastIndexAny(scrubbed[searchStart:cut], "?#&;")
	if delim >= 0 {
		paramStart = searchStart + delim + 1
	} else if startedInQuery {
		paramStart = searchStart
	} else {
		return -1, -1, false
	}
	seg := scrubbed[paramStart:]
	if term := indexQueryValueTerminator(seg); term >= 0 {
		seg = seg[:term]
	}
	rawKey, rawVal, hasEq := strings.Cut(seg, "=")
	if !hasEq {
		return paramStart, -1, false
	}
	eqIdx = paramStart + len(rawKey)
	decKey, err := url.QueryUnescape(rawKey)
	if err != nil {
		decKey = rawKey
	}
	decVal, err := url.QueryUnescape(rawVal)
	if err != nil {
		decVal = rawVal
	}
	sensitive = ShouldMaskEntry(rawKey, rawVal, nil) || ShouldMaskEntry(decKey, decVal, nil)
	return paramStart, eqIdx, sensitive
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
