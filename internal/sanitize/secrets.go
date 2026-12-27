package sanitize

import (
	"cmp"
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
	trailingDigitRe = regexp.MustCompile(`\d+$`)
	dsnUserinfoRe   = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)([^\s/?#"'<>\\` + "`" + `]+)@`)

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

// ShouldMaskEntry reports whether a recorded key/value pair must be auto-redacted.
func ShouldMaskEntry(name string, value any, unwrap MaskedUnwrapper) bool {
	if _, ok := unwrapMasked(value, unwrap); ok {
		return true
	}
	words := normalizeKeyWords(name)
	sensitive, strict := classifyKeyWords(words)
	if !sensitive {
		return false
	}
	if isNumericValue(value) && slices.Contains(words, "token") && !strict {
		return false
	}
	return true
}

func isNumericValue(v any) bool {
	if v == nil {
		return false
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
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
func ScrubDSNCredentials(text string) string {
	if !strings.Contains(text, "://") || !strings.Contains(text, "@") {
		return text
	}
	return dsnUserinfoRe.ReplaceAllString(text, "${1}"+RedactedPlaceholder+"@")
}

func extractDSNSecrets(raw string, sink map[string]struct{}) bool {
	if sink == nil || !strings.Contains(raw, "://") || !strings.Contains(raw, "@") {
		return false
	}
	truncated := false
	for _, match := range dsnUserinfoRe.FindAllStringSubmatch(raw, -1) {
		userinfo := match[2]
		if userinfo == "" || userinfo == RedactedPlaceholder {
			continue
		}
		if recordSecretText(userinfo, sink) {
			truncated = true
		}
		if _, pw, ok := strings.Cut(userinfo, ":"); ok && pw != "" && pw != RedactedPlaceholder {
			if recordSecretText(pw, sink) {
				truncated = true
			}
			if unescaped, err := url.PathUnescape(pw); err == nil && unescaped != pw {
				if recordSecretText(unescaped, sink) {
					truncated = true
				}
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

func recordURLSecret(u *url.URL, sink map[string]struct{}) bool {
	if u == nil {
		return false
	}
	truncated := recordSecretText(u.String(), sink)
	if u.User != nil {
		if recordSecretText(u.User.String(), sink) {
			truncated = true
		}
		if pw, ok := u.User.Password(); ok {
			if recordSecretText(pw, sink) {
				truncated = true
			}
		}
	}
	return truncated
}

func recordSecretNode(raw any, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) bool {
	if sink == nil || raw == nil {
		return false
	}
	if depth > MaxRecordDepth {
		return true
	}
	if budget == nil {
		b := MaxSecretHarvestNodes
		budget = &b
	}
	if *budget <= 0 {
		return true
	}
	*budget--
	if inner, ok := unwrapMasked(raw, unwrap); ok {
		return recordSecretNode(inner, sink, depth+1, budget, unwrap)
	}
	switch v := raw.(type) {
	case string:
		return recordSecretString(v, sink)
	case []byte:
		if len(v) > maxHarvestBytes {
			recordSecretString(string(v[:maxHarvestBytes]), sink)
			return true
		}
		return recordSecretString(string(v), sink)
	case *url.URL:
		return recordURLSecret(v, sink)
	case url.URL:
		return recordURLSecret(&v, sink)
	case map[string]any: //allow:dynamic-map recursively extracts secrets from arbitrary Params values
		return recordSecretMapAny(v, sink, depth+1, budget, unwrap)
	case []any:
		return recordSecretSliceAny(v, sink, depth+1, budget, unwrap)
	default:
		return recordSecretReflect(raw, sink, depth, budget, unwrap)
	}
}

func recordSecretMapAny(m map[string]any, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) bool { //allow:dynamic-map recursively extracts secrets from arbitrary Params values
	truncated := false
	for _, child := range m {
		if *budget <= 0 {
			return true
		}
		if recordSecretNode(child, sink, depth, budget, unwrap) {
			truncated = true
		}
	}
	return truncated
}

func recordSecretSliceAny(s []any, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) bool {
	truncated := false
	for _, child := range s {
		if *budget <= 0 {
			return true
		}
		if recordSecretNode(child, sink, depth, budget, unwrap) {
			truncated = true
		}
	}
	return truncated
}

func recordSecretInterfaces(raw any, sink map[string]struct{}) bool {
	truncated := false
	if s, ok := raw.(fmt.Stringer); ok {
		if recordSecretString(s.String(), sink) {
			truncated = true
		}
	}
	if e, ok := raw.(error); ok {
		if recordSecretString(e.Error(), sink) {
			truncated = true
		}
	}
	if tm, ok := raw.(encoding.TextMarshaler); ok {
		if b, err := tm.MarshalText(); err == nil {
			if len(b) > maxHarvestBytes {
				recordSecretString(string(b[:maxHarvestBytes]), sink)
				truncated = true
			} else if recordSecretString(string(b), sink) {
				truncated = true
			}
		}
	}
	return truncated
}

func recordSecretUnwrap(raw any, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) bool {
	truncated := false
	switch u := raw.(type) {
	case interface{ Unwrap() error }:
		if inner := u.Unwrap(); inner != nil {
			if recordSecretNode(inner, sink, depth+1, budget, unwrap) {
				truncated = true
			}
		}
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			if *budget <= 0 {
				return true
			}
			if inner != nil && recordSecretNode(inner, sink, depth+1, budget, unwrap) {
				truncated = true
			}
		}
	}
	return truncated
}

func recordSecretMap(rv reflect.Value, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) bool {
	truncated := false
	iter := rv.MapRange()
	for iter.Next() {
		if *budget <= 0 {
			return true
		}
		if recordSecretNode(iter.Value().Interface(), sink, depth, budget, unwrap) {
			truncated = true
		}
	}
	return truncated
}

func recordSecretStruct(rv reflect.Value, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) bool {
	truncated := false
	for _, f := range rv.Fields() {
		if !f.CanInterface() {
			continue
		}
		if *budget <= 0 {
			return true
		}
		if recordSecretNode(f.Interface(), sink, depth, budget, unwrap) {
			truncated = true
		}
	}
	return truncated
}

func recordSecretReflect(raw any, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) bool {
	rv := reflect.ValueOf(raw)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return false
	}
	truncated := recordSecretInterfaces(raw, sink)
	if recordSecretUnwrap(raw, sink, depth, budget, unwrap) {
		truncated = true
	}
	if rv.Kind() == reflect.Pointer {
		return recordSecretNode(rv.Elem().Interface(), sink, depth+1, budget, unwrap) || truncated
	}
	switch rv.Kind() {
	case reflect.String:
		return recordSecretString(rv.String(), sink) || truncated
	case reflect.Slice, reflect.Array:
		return recordSecretSeq(rv, sink, depth+1, budget, unwrap) || truncated
	case reflect.Map:
		return recordSecretMap(rv, sink, depth+1, budget, unwrap) || truncated
	case reflect.Struct:
		return recordSecretStruct(rv, sink, depth+1, budget, unwrap) || truncated
	}
	return truncated
}

func recordSecretSeq(rv reflect.Value, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) bool {
	if rv.Type().Elem().Kind() == reflect.Uint8 {
		n := min(rv.Len(), maxHarvestBytes)
		buf := make([]byte, n)
		for i := range n {
			if v := rv.Index(i).Uint(); v <= math.MaxUint8 {
				buf[i] = byte(v)
			}
		}
		strTrunc := recordSecretString(string(buf), sink)
		return rv.Len() > maxHarvestBytes || strTrunc
	}
	truncated := false
	for i := range rv.Len() {
		if *budget <= 0 {
			return true
		}
		if recordSecretNode(rv.Index(i).Interface(), sink, depth, budget, unwrap) {
			truncated = true
		}
	}
	return truncated
}

// RecordSecret harvests all candidate secret forms directly from raw up to a bounded node,
// depth, byte, and line budget. It returns true when traversal hit a bound and callers
// requiring strict scrubbing should fail closed.
func RecordSecret(raw any, sink map[string]struct{}, unwrap MaskedUnwrapper) bool {
	return recordSecretNode(raw, sink, 0, nil, unwrap)
}

// HarvestSecrets collects secrets from masked values and sensitive map entries up to a bounded node budget.
func HarvestSecrets(value any, sink map[string]struct{}, key string, unwrap MaskedUnwrapper) {
	collectSecrets(value, sink, key, 0, nil, unwrap)
}

func collectSecrets(value any, sink map[string]struct{}, key string, depth int, budget *int, unwrap MaskedUnwrapper) {
	if sink == nil || depth > MaxRecordDepth || value == nil {
		return
	}
	if budget == nil {
		b := MaxSecretHarvestNodes
		budget = &b
	}
	if *budget <= 0 {
		return
	}
	*budget--

	if inner, isMasked := unwrapMasked(value, unwrap); isMasked {
		recordSecretNode(inner, sink, depth, budget, unwrap)
		return
	}
	if key != "" && ShouldMaskEntry(key, value, unwrap) {
		recordSecretNode(value, sink, depth, budget, unwrap)
		return
	}

	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Pointer || !rv.IsNil() {
		if e, ok := value.(error); ok {
			extractDSNSecrets(e.Error(), sink)
		}
	}
	switch rv.Kind() {
	case reflect.String:
		extractDSNSecrets(rv.String(), sink)
	case reflect.Pointer:
		if !rv.IsNil() {
			collectSecrets(rv.Elem().Interface(), sink, key, depth+1, budget, unwrap)
		}
	case reflect.Map:
		harvestMapSecrets(rv, sink, depth+1, budget, unwrap)
	case reflect.Slice, reflect.Array:
		harvestSeqSecrets(rv, sink, depth+1, budget, unwrap)
	case reflect.Struct:
		harvestStructSecrets(rv, sink, depth+1, budget, unwrap)
	}
}

func harvestMapSecrets(rv reflect.Value, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) {
	iter := rv.MapRange()
	for iter.Next() && *budget > 0 {
		childKey := ""
		if iter.Key().Kind() == reflect.String {
			childKey = iter.Key().String()
		}
		collectSecrets(iter.Value().Interface(), sink, childKey, depth, budget, unwrap)
	}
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

func harvestSeqSecrets(rv reflect.Value, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) {
	elem := rv.Type().Elem()
	if elem.Kind() == reflect.Uint8 {
		n := min(rv.Len(), maxHarvestBytes)
		if rv.Kind() == reflect.Slice && elem.PkgPath() == "" {
			extractDSNSecrets(string(rv.Bytes()[:n]), sink)
			return
		}
		buf := make([]byte, n)
		for i := range n {
			if v := rv.Index(i).Uint(); v <= math.MaxUint8 {
				buf[i] = byte(v)
			}
		}
		extractDSNSecrets(string(buf), sink)
		return
	}
	if elem.PkgPath() == "" && isBuiltinScalarKind(elem.Kind()) {
		return
	}
	for i := range rv.Len() {
		if *budget <= 0 {
			return
		}
		collectSecrets(rv.Index(i).Interface(), sink, "", depth, budget, unwrap)
	}
}

func harvestStructSecrets(rv reflect.Value, sink map[string]struct{}, depth int, budget *int, unwrap MaskedUnwrapper) {
	for sf, f := range rv.Fields() {
		if *budget <= 0 {
			return
		}
		if f.CanInterface() {
			collectSecrets(f.Interface(), sink, sf.Name, depth, budget, unwrap)
		}
	}
}
