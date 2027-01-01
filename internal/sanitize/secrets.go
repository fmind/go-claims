package sanitize

import (
	"cmp"
	"context"
	"encoding"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"math"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	RedactedPlaceholder         = "***"
	MaxRecordDepth              = 6
	MaxCollectionItems          = 32
	MaxSecretHarvestNodes       = 256
	maxHarvestBytes             = 64 << 10
	maxSecretVariantBytes       = 16 << 10
	maxSecretLines              = 64
	MinTransientSecretLen       = 4
	MinTruncatedSecretPrefixLen = 16
)

var (
	trailingDigitRe  = regexp.MustCompile(`\d+$`)
	safeIdentValueRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	dsnUserinfoRe    = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)([^\s/?#"<>\\` + "`" + `]+)@`)
	urlTokenRe       = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://(?:<tmp>|[^\s"'<>` + "`" + `])+`)

	strictSensitiveWords = map[string]struct{}{
		"apikey":        {},
		"authorization": {},
		"bearer":        {},
		"cookie":        {},
		"credential":    {},
		"dsn":           {},
		"jwt":           {},
		"passphrase":    {},
		"passwd":        {},
		"password":      {},
		"secret":        {},
	}

	ambientSensitiveWords = map[string]struct{}{
		"auth":    {},
		"session": {},
		"token":   {},
	}

	nonSecretMetadataSuffixes = map[string]struct{}{
		"count":    {},
		"enabled":  {},
		"len":      {},
		"length":   {},
		"limit":    {},
		"max":      {},
		"method":   {},
		"min":      {},
		"mode":     {},
		"provider": {},
		"required": {},
		"scheme":   {},
		"size":     {},
		"state":    {},
		"status":   {},
		"total":    {},
		"type":     {},
	}

	sensitiveBigrams = map[[2]string]struct{}{
		{"access", "key"}:    {},
		{"api", "key"}:       {},
		{"auth", "token"}:    {},
		{"client", "secret"}: {},
		{"private", "key"}:   {},
		{"secret", "key"}:    {},
	}

	sensitiveCompounds = []string{
		"apikey",
		"accesskey",
		"privatekey",
		"secretkey",
		"clientsecret",
		"authtoken",
	}
)

// MaskedUnwrapper unwraps an opaque secret wrapper such as claims.MaskedValue.
type MaskedUnwrapper func(any) (any, bool)

func unwrapMasked(v any, unwrap MaskedUnwrapper) (any, bool) {
	if unwrap == nil || v == nil {
		return nil, false
	}
	return unwrap(v)
}

func errUnsupportedValueType(value any) error {
	return fmt.Errorf("record accepts JSON-safe scalars, slices, or string-keyed maps, not %T; pass an explicit deterministic string instead", value)
}

func errRawByteSlice(value any) error {
	return fmt.Errorf("record does not accept raw %T; pass string(b) or claims.Mask(b) instead", value)
}

func errNonStringMapKey(keyType reflect.Type) error {
	return fmt.Errorf("record map keys must be string, got %s", keyType)
}

func normalizeKeyWords(name string) []string {
	cleaned := StripUnsafeUnicode(name, false)
	expanded := camelBoundaryRe.ReplaceAllString(cleaned, "${1}${3}_${2}${4}")
	parts := nonAlnumRe.Split(strings.ToLower(expanded), -1)
	words := make([]string, 0, len(parts))
	for _, raw := range parts {
		if raw == "" {
			continue
		}
		base := trailingDigitRe.ReplaceAllString(raw, "")
		if base == "" {
			base = raw
		}
		if _, keep := nonSecretMetadataSuffixes[base]; !keep && len(base) > 3 && strings.HasSuffix(base, "s") && !strings.HasSuffix(base, "ss") && !strings.HasSuffix(base, "us") && !strings.HasSuffix(base, "is") {
			base = base[:len(base)-1]
		}
		words = append(words, base)
	}
	return words
}

func hasStrictSecretWord(words []string) bool {
	for _, w := range words {
		if _, ok := strictSensitiveWords[w]; ok {
			return true
		}
	}
	for i := range len(words) - 1 {
		if _, ok := sensitiveBigrams[[2]string{words[i], words[i+1]}]; ok {
			return true
		}
	}
	collapsed := strings.Join(words, "")
	for _, comp := range sensitiveCompounds {
		if strings.Contains(collapsed, comp) {
			return true
		}
	}
	return false
}

func classifyKeyWords(words []string) (sensitive, strict bool) {
	if len(words) == 0 {
		return false, false
	}
	if hasStrictSecretWord(words) {
		return true, true
	}
	hasAmbient := false
	for _, w := range words {
		if _, ok := ambientSensitiveWords[w]; ok {
			hasAmbient = true
			break
		}
	}
	if !hasAmbient {
		return false, false
	}
	if len(words) >= 2 {
		if _, ok := nonSecretMetadataSuffixes[words[len(words)-1]]; ok {
			return false, false
		}
	}
	return true, false
}

// IsSensitiveKey reports whether key matches sensitive terms across snake/kebab/camelCase.
func IsSensitiveKey(name string) bool {
	sensitive, _ := classifyKeyWords(normalizeKeyWords(name))
	return sensitive
}

func isSafeIdentifierMetadataKey(words []string) bool {
	n := len(words)
	if n < 2 {
		return false
	}
	if n == 2 && words[0] == "cookie" && words[1] == "name" {
		return true
	}
	prev, last := words[n-2], words[n-1]
	return (prev == "header" && last == "name") || (prev == "env" && (last == "name" || last == "var"))
}

func isSafeIdentifierReflectScalar(rv reflect.Value) bool {
	if !rv.IsValid() || rv.Kind() != reflect.String {
		return false
	}
	return safeIdentValueRe.MatchString(rv.String())
}

func isNumericReflectKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func shouldMaskReflectValue(name string, rv reflect.Value) bool {
	words := normalizeKeyWords(name)
	sensitive, strict := classifyKeyWords(words)
	if !sensitive {
		return false
	}
	if rv.IsValid() && rv.Kind() == reflect.Interface && !rv.IsNil() {
		rv = rv.Elem()
	}
	if isSafeIdentifierMetadataKey(words) && isSafeIdentifierReflectScalar(rv) {
		return false
	}
	if rv.IsValid() && isNumericReflectKind(rv.Kind()) && slices.Contains(words, "token") && !strict {
		return false
	}
	return true
}

// ShouldMaskEntry reports whether a recorded key/value pair must be auto-redacted.
func ShouldMaskEntry(name string, value any, unwrap MaskedUnwrapper) bool {
	if _, ok := unwrapMasked(value, unwrap); ok {
		return true
	}
	if value == nil {
		return shouldMaskReflectValue(name, reflect.Value{})
	}
	return shouldMaskReflectValue(name, reflect.ValueOf(value))
}

// ScrubSecrets replaces non-trivial secret strings (and truncated prefixes >= 16 bytes) with "***".
func ScrubSecrets(text string, secrets map[string]struct{}) string {
	return redactSecrets(text, secrets, true)
}

func sortSecretStrings(secrets map[string]struct{}) []string {
	if len(secrets) == 0 {
		return nil
	}
	ordered := slices.Collect(maps.Keys(secrets))
	slices.SortFunc(ordered, func(a, b string) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return ordered
}

func prepareOrderedSecrets(secrets map[string]struct{}, scrubber *PathScrubber) []string {
	if len(secrets) == 0 {
		return nil
	}
	return sortSecretStrings(augmentSecrets(secrets, scrubber))
}

func redactSecrets(text string, secrets map[string]struct{}, matchTruncated bool) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	return redactOrderedSecrets(text, sortSecretStrings(secrets), matchTruncated)
}

func redactOrderedSecrets(text string, ordered []string, matchTruncated bool) string {
	if text == "" || len(ordered) == 0 {
		return text
	}
	for _, secret := range ordered {
		if len(secret) < MinTransientSecretLen {
			continue
		}
		if strings.Contains(text, secret) {
			text = strings.ReplaceAll(text, secret, RedactedPlaceholder)
		}
		if matchTruncated && len(secret) >= MinTruncatedSecretPrefixLen {
			text = scrubTruncatedPrefix(text, secret)
		}
	}
	return text
}

func scrubTruncatedPrefix(text, secret string) string {
	hasMarker := strings.HasSuffix(text, TruncationMarker)
	body := text
	if hasMarker {
		body = strings.TrimSuffix(text, TruncationMarker)
	}
	prefix := secret[:MinTruncatedSecretPrefixLen]
	start := 0
	for {
		idx := strings.Index(body[start:], prefix)
		if idx == -1 {
			return text
		}
		abs := start + idx
		if strings.HasPrefix(secret, body[abs:]) {
			redacted := body[:abs] + RedactedPlaceholder
			if hasMarker {
				redacted += TruncationMarker
			}
			return redacted
		}
		start = abs + 1
	}
}

func addSecretCandidate(candidate string, sink map[string]struct{}) {
	if len(candidate) >= MinTransientSecretLen {
		sink[candidate] = struct{}{}
	}
}

func addEncodedSecretVariants(raw string, sink map[string]struct{}) {
	addSecretCandidate(raw, sink)
	addSecretCandidate(StripUnsafeUnicode(raw, false), sink)
	quoted := strconv.Quote(raw)
	if len(quoted) >= 2 {
		addSecretCandidate(quoted[1:len(quoted)-1], sink)
	}
	if b, err := json.Marshal(raw, jsontext.EscapeForHTML(false)); err == nil && len(b) >= 2 {
		addSecretCandidate(string(b[1:len(b)-1]), sink)
	}
}

func recordSecretText(raw string, sink map[string]struct{}) bool {
	truncated := len(raw) > maxHarvestBytes
	if truncated {
		raw = raw[:maxHarvestBytes]
	}
	if len(raw) <= maxSecretVariantBytes {
		addEncodedSecretVariants(raw, sink)
	} else {
		addSecretCandidate(raw, sink)
		addSecretCandidate(StripUnsafeUnicode(raw, false), sink)
	}
	if !strings.ContainsAny(raw, "\r\n") {
		return truncated
	}
	normalized := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(raw)
	lines := 0
	for line := range strings.SplitSeq(normalized, "\n") {
		lines++
		if lines > maxSecretLines {
			return true
		}
		addSecretCandidate(strings.TrimSpace(line), sink)
		if len(line) <= maxSecretVariantBytes {
			addEncodedSecretVariants(line, sink)
		} else {
			addSecretCandidate(line, sink)
			addSecretCandidate(StripUnsafeUnicode(line, false), sink)
		}
	}
	return truncated
}

// ScrubDSNCredentials replaces embedded URL/DSN userinfo credentials (scheme://user:pass@) with scheme://***@.
func splitURLTrailingPunct(raw string) (urlPart, tail string) {
	end := len(raw)
	for end > 0 {
		switch raw[end-1] {
		case '.', ',', ';', ':', ')', ']', '}':
			end--
		default:
			return raw[:end], raw[end:]
		}
	}
	return raw[:end], raw[end:]
}

func scrubURLQueryString(rawQuery string) string {
	if rawQuery == "" {
		return rawQuery
	}
	var b strings.Builder
	b.Grow(len(rawQuery))
	changed := false
	for rest := rawQuery; rest != ""; {
		sepIdx := strings.IndexAny(rest, "&;")
		var part string
		var sep byte
		if sepIdx < 0 {
			part = rest
			rest = ""
		} else {
			part = rest[:sepIdx]
			sep = rest[sepIdx]
			rest = rest[sepIdx+1:]
		}
		if rawKey, rawVal, hasVal := strings.Cut(part, "="); hasVal && rawVal != "" && rawVal != RedactedPlaceholder {
			decKey, err := url.QueryUnescape(rawKey)
			if err != nil {
				decKey = rawKey
			}
			decVal, err := url.QueryUnescape(rawVal)
			if err != nil {
				decVal = rawVal
			}
			if ShouldMaskEntry(rawKey, rawVal, nil) || ShouldMaskEntry(decKey, decVal, nil) {
				b.WriteString(rawKey)
				b.WriteByte('=')
				b.WriteString(RedactedPlaceholder)
				changed = true
			} else {
				b.WriteString(part)
			}
		} else {
			b.WriteString(part)
		}
		if sep != 0 {
			b.WriteByte(sep)
		}
	}
	if !changed {
		return rawQuery
	}
	return b.String()
}

// ScrubDSNCredentials replaces embedded URL/DSN userinfo credentials (scheme://user:pass@)
// and sensitive URL query or fragment parameters (such as ?api_key=... or #access_token=...) with ***.
func ScrubDSNCredentials(text string) string {
	if !strings.Contains(text, "://") {
		return text
	}
	out := text
	if strings.Contains(out, "@") {
		out = dsnUserinfoRe.ReplaceAllString(out, "${1}"+RedactedPlaceholder+"@")
	}
	if !strings.ContainsAny(out, "?#") {
		return out
	}
	return urlTokenRe.ReplaceAllStringFunc(out, func(tok string) string {
		urlPart, tail := splitURLTrailingPunct(tok)
		beforeFrag, rawFrag, hasFrag := strings.Cut(urlPart, "#")
		beforeQ, rawQuery, hasQuery := strings.Cut(beforeFrag, "?")
		scrubbedQuery := rawQuery
		if hasQuery && rawQuery != "" {
			scrubbedQuery = scrubURLQueryString(rawQuery)
		}
		scrubbedFrag := rawFrag
		if hasFrag && rawFrag != "" && strings.Contains(rawFrag, "=") {
			scrubbedFrag = scrubURLQueryString(rawFrag)
		}
		if scrubbedQuery == rawQuery && scrubbedFrag == rawFrag {
			return tok
		}
		var b strings.Builder
		b.Grow(len(tok))
		b.WriteString(beforeQ)
		if hasQuery {
			b.WriteByte('?')
			b.WriteString(scrubbedQuery)
		}
		if hasFrag {
			b.WriteByte('#')
			b.WriteString(scrubbedFrag)
		}
		b.WriteString(tail)
		return b.String()
	})
}

func recordEscapedSecret(raw string, sink map[string]struct{}) bool {
	if raw == "" || raw == RedactedPlaceholder {
		return false
	}
	truncated := recordSecretText(raw, sink)
	if unescaped, err := url.PathUnescape(raw); err == nil && unescaped != raw {
		truncated = recordSecretText(unescaped, sink) || truncated
	}
	return truncated
}

func extractDSNSecrets(raw string, sink map[string]struct{}) bool {
	if sink == nil || !strings.Contains(raw, "://") {
		return false
	}
	truncated := false
	if strings.Contains(raw, "@") {
		for _, match := range dsnUserinfoRe.FindAllStringSubmatch(raw, -1) {
			userinfo := match[2]
			if userinfo == "" || userinfo == RedactedPlaceholder {
				continue
			}
			truncated = recordSecretText(userinfo, sink) || truncated
			if user, pw, ok := strings.Cut(userinfo, ":"); ok && pw != "" {
				truncated = recordEscapedSecret(pw, sink) || truncated
				if len(pw) < MinTransientSecretLen && user != "" {
					truncated = recordEscapedSecret(user, sink) || truncated
				}
			} else {
				truncated = recordEscapedSecret(user, sink) || truncated
			}
		}
	}
	if strings.ContainsAny(raw, "?#") {
		for _, tok := range urlTokenRe.FindAllString(raw, -1) {
			urlPart, _ := splitURLTrailingPunct(tok)
			beforeFrag, rawFrag, hasFrag := strings.Cut(urlPart, "#")
			if _, rawQuery, hasQuery := strings.Cut(beforeFrag, "?"); hasQuery && rawQuery != "" {
				truncated = recordURLQuerySecrets(rawQuery, sink) || truncated
			}
			if hasFrag && rawFrag != "" && strings.Contains(rawFrag, "=") {
				truncated = recordURLQuerySecrets(rawFrag, sink) || truncated
			}
		}
	}
	return truncated
}

func recordSecretString(raw string, sink map[string]struct{}) bool {
	t1 := recordSecretText(raw, sink)
	t2 := extractDSNSecrets(raw, sink)
	return t1 || t2
}

var (
	contextIfaceType = reflect.TypeFor[context.Context]()
	urlStructType    = reflect.TypeFor[url.URL]()
	urlUserinfoType  = reflect.TypeFor[url.Userinfo]()
)

func shouldSkipOpaqueRuntimeType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	if t.Implements(contextIfaceType) {
		return true
	}
	if t.PkgPath() == "testing" {
		return true
	}
	if t.Kind() == reflect.Pointer && t.Elem().PkgPath() == "testing" {
		return true
	}
	return false
}

func recordURLUserinfo(user *url.Userinfo, sink map[string]struct{}) bool {
	if user == nil {
		return false
	}
	encoded := user.String()
	truncated := recordSecretText(encoded, sink)
	encUser, encPw, _ := strings.Cut(encoded, ":")
	if pw, ok := user.Password(); ok && pw != "" {
		truncated = recordSecretText(pw, sink) || truncated
		if encPw != "" && encPw != pw {
			truncated = recordSecretText(encPw, sink) || truncated
		}
		if esc := url.PathEscape(pw); esc != "" && esc != pw {
			truncated = recordSecretText(esc, sink) || truncated
		}
		if qesc := url.QueryEscape(pw); qesc != "" && qesc != pw {
			truncated = recordSecretText(qesc, sink) || truncated
		}
		if len(pw) >= MinTransientSecretLen {
			return truncated
		}
	}
	if name := user.Username(); name != "" {
		truncated = recordSecretText(name, sink) || truncated
	}
	if encUser != "" && encUser != encoded {
		truncated = recordSecretText(encUser, sink) || truncated
	}
	return truncated
}

func reconstructUnexportedUserinfo(rv reflect.Value) *url.Userinfo {
	if !rv.IsValid() || rv.Kind() != reflect.Struct || rv.Type() != urlUserinfoType {
		return nil
	}
	uField := rv.FieldByName("username")
	pField := rv.FieldByName("password")
	setField := rv.FieldByName("passwordSet")
	if !uField.IsValid() || uField.Kind() != reflect.String {
		return nil
	}
	u := uField.String()
	if setField.IsValid() && setField.Kind() == reflect.Bool && setField.Bool() && pField.IsValid() && pField.Kind() == reflect.String {
		return url.UserPassword(u, pField.String())
	}
	if u != "" {
		return url.User(u)
	}
	return nil
}

func reconstructUnexportedURL(rv reflect.Value) *url.URL {
	if !rv.IsValid() || rv.Kind() != reflect.Struct || rv.Type() != urlStructType {
		return nil
	}
	strField := func(name string) string {
		if f := rv.FieldByName(name); f.IsValid() && f.Kind() == reflect.String {
			return f.String()
		}
		return ""
	}
	boolField := func(name string) bool {
		if f := rv.FieldByName(name); f.IsValid() && f.Kind() == reflect.Bool {
			return f.Bool()
		}
		return false
	}
	var user *url.Userinfo
	if uf := rv.FieldByName("User"); uf.IsValid() && uf.Kind() == reflect.Pointer && !uf.IsNil() {
		user = reconstructUnexportedUserinfo(uf.Elem())
	}
	return &url.URL{
		Scheme:      strField("Scheme"),
		Opaque:      strField("Opaque"),
		User:        user,
		Host:        strField("Host"),
		Path:        strField("Path"),
		RawPath:     strField("RawPath"),
		OmitHost:    boolField("OmitHost"),
		ForceQuery:  boolField("ForceQuery"),
		RawQuery:    strField("RawQuery"),
		Fragment:    strField("Fragment"),
		RawFragment: strField("RawFragment"),
	}
}

func recordURLQuerySecrets(rawQuery string, sink map[string]struct{}) bool {
	if rawQuery == "" || sink == nil {
		return false
	}
	truncated := false
	for part := range strings.FieldsFuncSeq(rawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		if part == "" {
			continue
		}
		rawKey, rawVal, hasVal := strings.Cut(part, "=")
		if !hasVal || rawVal == "" {
			continue
		}
		decKey, err := url.QueryUnescape(rawKey)
		if err != nil {
			decKey = rawKey
		}
		decVal, err := url.QueryUnescape(rawVal)
		if err != nil {
			decVal = rawVal
		}
		if !ShouldMaskEntry(rawKey, rawVal, nil) && !ShouldMaskEntry(decKey, decVal, nil) {
			continue
		}
		if recordSecretString(rawVal, sink) {
			truncated = true
		}
		if decVal != rawVal && recordSecretString(decVal, sink) {
			truncated = true
		}
		if esc := url.QueryEscape(decVal); esc != "" && esc != rawVal && esc != decVal && recordSecretString(esc, sink) {
			truncated = true
		}
		if pesc := url.PathEscape(decVal); pesc != "" && pesc != rawVal && pesc != decVal && recordSecretString(pesc, sink) {
			truncated = true
		}
	}
	return truncated
}

func recordURLFragmentSecrets(rawFrag string, sink map[string]struct{}) bool {
	if rawFrag == "" || !strings.Contains(rawFrag, "=") {
		return false
	}
	return recordURLQuerySecrets(rawFrag, sink)
}

func rawURLFragment(u *url.URL) string {
	if u == nil {
		return ""
	}
	if u.RawFragment != "" {
		return u.RawFragment
	}
	return u.Fragment
}

func harvestURLParts(u *url.URL, sink map[string]struct{}) bool {
	if u == nil {
		return false
	}
	truncated := extractDSNSecrets(u.String(), sink)
	truncated = recordURLUserinfo(u.User, sink) || truncated
	truncated = recordURLQuerySecrets(u.RawQuery, sink) || truncated
	return recordURLFragmentSecrets(rawURLFragment(u), sink) || truncated
}

func recordURLSecret(u *url.URL, sink map[string]struct{}) bool {
	if u == nil {
		return false
	}
	truncated := recordSecretString(u.String(), sink)
	truncated = recordURLUserinfo(u.User, sink) || truncated
	for _, part := range []string{u.RawQuery, u.Opaque, u.Fragment, u.RawFragment} {
		if part != "" && recordSecretString(part, sink) {
			truncated = true
		}
	}
	truncated = recordURLQuerySecrets(u.RawQuery, sink) || truncated
	return recordURLFragmentSecrets(rawURLFragment(u), sink) || truncated
}

type secretWalker struct {
	sink                       map[string]struct{}
	budget                     *int
	secretTruncated            *bool
	unwrap                     MaskedUnwrapper
	failClosedOnCompositeLimit bool
}

func newSecretWalker(sink map[string]struct{}, unwrap MaskedUnwrapper) secretWalker {
	b := MaxSecretHarvestNodes
	st := false
	return secretWalker{sink: sink, budget: &b, secretTruncated: &st, unwrap: unwrap}
}

func newStrictTailWalker(sink map[string]struct{}, unwrap MaskedUnwrapper) secretWalker {
	w := newSecretWalker(sink, unwrap)
	w.failClosedOnCompositeLimit = true
	return w
}

func canContainNestedSecret(rv reflect.Value) bool {
	if !rv.IsValid() {
		return false
	}
	k := rv.Kind()
	if isBuiltinScalarKind(k) {
		return false
	}
	if (k == reflect.Slice || k == reflect.Array) && rv.Type().Elem().PkgPath() == "" && rv.Type().Elem().Kind() != reflect.Uint8 && isBuiltinScalarKind(rv.Type().Elem().Kind()) {
		return false
	}
	return true
}

func (w secretWalker) markSecretTruncated() {
	if w.secretTruncated != nil {
		*w.secretTruncated = true
	}
}

func (w secretWalker) walk(value any, key string, depth int, forceAll bool) bool {
	if w.sink == nil || value == nil {
		return false
	}
	return w.walkValue(reflect.ValueOf(value), key, depth, forceAll)
}

func (w secretWalker) walkValue(rv reflect.Value, key string, depth int, forceAll bool) bool {
	if w.sink == nil || !rv.IsValid() {
		return false
	}
	if rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return false
		}
		rv = rv.Elem()
	}
	if !forceAll && key == "" && isBuiltinScalarKind(rv.Kind()) {
		return false
	}
	if shouldSkipOpaqueRuntimeType(rv.Type()) {
		return false
	}
	if depth > MaxRecordDepth || *w.budget <= 0 {
		if forceAll ||
			(key != "" && shouldMaskReflectValue(key, rv)) ||
			(rv.CanInterface() && func() bool { _, ok := unwrapMasked(rv.Interface(), w.unwrap); return ok }()) ||
			(w.failClosedOnCompositeLimit && canContainNestedSecret(rv)) {
			w.markSecretTruncated()
		}
		return true
	}
	*w.budget--

	canIface := rv.CanInterface()
	var raw any
	if canIface {
		raw = rv.Interface()
		if inner, isMasked := unwrapMasked(raw, w.unwrap); isMasked {
			nextDepth := depth
			if forceAll {
				nextDepth = depth + 1
			}
			trunc := w.walk(inner, "", nextDepth, true)
			if trunc {
				w.markSecretTruncated()
			}
			return trunc
		}
		if !forceAll && key != "" && ShouldMaskEntry(key, raw, w.unwrap) {
			trunc := w.walkValue(rv, "", depth, true)
			if trunc {
				w.markSecretTruncated()
			}
			return trunc
		}
		if forceAll {
			if done, trunc := w.recordDirect(raw); done {
				if trunc {
					w.markSecretTruncated()
				}
				return trunc
			}
		}
	} else if !forceAll && key != "" && shouldMaskReflectValue(key, rv) {
		trunc := w.walkValue(rv, "", depth, true)
		if trunc {
			w.markSecretTruncated()
		}
		return trunc
	}
	trunc := w.walkReflect(rv, raw, canIface, key, depth, forceAll)
	if trunc && forceAll {
		w.markSecretTruncated()
	}
	return trunc
}

func (w secretWalker) recordDirect(raw any) (handled, truncated bool) {
	switch v := raw.(type) {
	case string:
		return true, recordSecretString(v, w.sink)
	case []byte:
		if len(v) > maxHarvestBytes {
			recordSecretString(string(v[:maxHarvestBytes]), w.sink)
			return true, true
		}
		return true, recordSecretString(string(v), w.sink)
	case *url.URL:
		return true, recordURLSecret(v, w.sink)
	case url.URL:
		return true, recordURLSecret(&v, w.sink)
	default:
		return false, false
	}
}

func (w secretWalker) walkReflect(rv reflect.Value, raw any, canIface bool, key string, depth int, forceAll bool) bool {
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return false
	}
	truncated := false
	if canIface {
		if forceAll {
			truncated = recordSecretInterfaces(raw, w.sink)
		} else {
			switch v := raw.(type) {
			case *url.URL:
				if harvestURLParts(v, w.sink) {
					w.markSecretTruncated()
					truncated = true
				}
				return truncated
			case url.URL:
				if harvestURLParts(&v, w.sink) {
					w.markSecretTruncated()
					truncated = true
				}
				return truncated
			case error:
				if extractDSNSecrets(v.Error(), w.sink) {
					w.markSecretTruncated()
					truncated = true
				}
			}
		}
		if w.walkUnwrap(raw, depth, forceAll) {
			truncated = true
		}
	}

	switch rv.Kind() {
	case reflect.Pointer:
		return w.walkValue(rv.Elem(), key, depth+1, forceAll) || truncated
	case reflect.String:
		if forceAll {
			return recordSecretString(rv.String(), w.sink) || truncated
		}
		if extractDSNSecrets(rv.String(), w.sink) {
			w.markSecretTruncated()
			truncated = true
		}
		return truncated
	case reflect.Slice, reflect.Array:
		return w.walkSeq(rv, depth+1, forceAll) || truncated
	case reflect.Map:
		return w.walkMap(rv, depth+1, forceAll) || truncated
	case reflect.Struct:
		if !canIface {
			switch rv.Type() {
			case urlStructType:
				u := reconstructUnexportedURL(rv)
				if u == nil {
					return truncated
				}
				if forceAll {
					if recordURLSecret(u, w.sink) {
						w.markSecretTruncated()
						truncated = true
					}
					return truncated
				}
				if harvestURLParts(u, w.sink) {
					w.markSecretTruncated()
					truncated = true
				}
				return truncated
			case urlUserinfoType:
				if recordURLUserinfo(reconstructUnexportedUserinfo(rv), w.sink) {
					w.markSecretTruncated()
					truncated = true
				}
				return truncated
			}
		}
		return w.walkStruct(rv, depth+1, forceAll) || truncated
	default:
		return truncated
	}
}

func recordSecretInterfaces(raw any, sink map[string]struct{}) bool {
	truncated := false
	if s, ok := raw.(fmt.Stringer); ok {
		truncated = recordSecretString(s.String(), sink) || truncated
	}
	if e, ok := raw.(error); ok {
		truncated = recordSecretString(e.Error(), sink) || truncated
	}
	if tm, ok := raw.(encoding.TextMarshaler); ok {
		if b, err := tm.MarshalText(); err == nil {
			if len(b) > maxHarvestBytes {
				recordSecretString(string(b[:maxHarvestBytes]), sink)
				truncated = true
			} else {
				truncated = recordSecretString(string(b), sink) || truncated
			}
		}
	}
	return truncated
}

func (w secretWalker) walkUnwrap(raw any, depth int, forceAll bool) bool {
	truncated := false
	switch u := raw.(type) {
	case interface{ Unwrap() error }:
		if inner := u.Unwrap(); inner != nil {
			truncated = w.walk(inner, "", depth+1, forceAll) || truncated
		}
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			if *w.budget <= 0 {
				if w.failClosedOnCompositeLimit {
					w.markSecretTruncated()
				}
				return true
			}
			if inner != nil {
				truncated = w.walk(inner, "", depth+1, forceAll) || truncated
			}
		}
	}
	return truncated
}

func readBoundedBytes(rv reflect.Value) (text string, overCap bool) {
	n := min(rv.Len(), maxHarvestBytes)
	overCap = rv.Len() > maxHarvestBytes
	if rv.CanInterface() && rv.Kind() == reflect.Slice && rv.Type().Elem().PkgPath() == "" {
		return string(rv.Bytes()[:n]), overCap
	}
	buf := make([]byte, n)
	for i := range n {
		if v := rv.Index(i).Uint(); v <= math.MaxUint8 {
			buf[i] = byte(v)
		}
	}
	return string(buf), overCap
}

func (w secretWalker) walkSeq(rv reflect.Value, depth int, forceAll bool) bool {
	elem := rv.Type().Elem()
	if elem.Kind() == reflect.Uint8 {
		text, overCap := readBoundedBytes(rv)
		if forceAll {
			return recordSecretString(text, w.sink) || overCap
		}
		extractDSNSecrets(text, w.sink)
		return false
	}
	if !forceAll && elem.PkgPath() == "" && isBuiltinScalarKind(elem.Kind()) {
		return false
	}
	truncated := false
	for i := range rv.Len() {
		if *w.budget <= 0 {
			if w.failClosedOnCompositeLimit {
				w.markSecretTruncated()
			}
			return true
		}
		if w.walkValue(rv.Index(i), "", depth, forceAll) {
			truncated = true
		}
	}
	return truncated
}

func (w secretWalker) walkMap(rv reflect.Value, depth int, forceAll bool) bool {
	truncated := false
	iter := rv.MapRange()
	for iter.Next() {
		if *w.budget <= 0 {
			if w.failClosedOnCompositeLimit {
				w.markSecretTruncated()
			}
			return true
		}
		childKey := ""
		if !forceAll && iter.Key().Kind() == reflect.String {
			childKey = iter.Key().String()
		}
		if w.walkValue(iter.Value(), childKey, depth, forceAll) {
			truncated = true
		}
	}
	return truncated
}

func (w secretWalker) walkStruct(rv reflect.Value, depth int, forceAll bool) bool {
	truncated := false
	for sf, f := range rv.Fields() {
		if *w.budget <= 0 {
			if w.failClosedOnCompositeLimit {
				w.markSecretTruncated()
			}
			return true
		}
		childKey := ""
		if !forceAll {
			childKey = sf.Name
		}
		if w.walkValue(f, childKey, depth, forceAll) {
			truncated = true
		}
	}
	return truncated
}

func isBuiltinScalarKind(k reflect.Kind) bool {
	switch k {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64,
		reflect.Complex64, reflect.Complex128:
		return true
	default:
		return false
	}
}

// RecordSecret harvests all candidate secret forms directly from raw up to a bounded node,
// depth, byte, and line budget. It returns true when traversal hit a bound and callers
// requiring strict scrubbing should fail closed.
func RecordSecret(raw any, sink map[string]struct{}, unwrap MaskedUnwrapper) bool {
	return newSecretWalker(sink, unwrap).walk(raw, "", 0, true)
}

// HarvestSecrets collects secrets from masked values and sensitive map entries up to a bounded node budget.
func HarvestSecrets(value any, sink map[string]struct{}, key string, unwrap MaskedUnwrapper) {
	newSecretWalker(sink, unwrap).walk(value, key, 0, false)
}

// HarvestSecretsStrict collects secrets from value and reports whether any masked, sensitive,
// or uninspected composite tail/depth branch hit a harvesting depth, node, byte, or line limit.
func HarvestSecretsStrict(value any, sink map[string]struct{}, key string, unwrap MaskedUnwrapper) bool {
	w := newStrictTailWalker(sink, unwrap)
	w.walk(value, key, 0, false)
	return *w.secretTruncated
}
