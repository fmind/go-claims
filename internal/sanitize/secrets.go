package sanitize

import (
	"cmp"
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

// Masked is implemented by wrapped secret values such as claims.MaskedValue.
type Masked interface {
	Raw() any
}

// unwrapMasked returns the inner secret value and true when v implements Masked (handling typed nil pointers).
func unwrapMasked(v any) (any, bool) {
	m, ok := v.(Masked)
	if !ok {
		return nil, false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil, true
	}
	return m.Raw(), true
}

func normalizeKeyWords(name string) []string {
	cleaned := StripUnsafeUnicode(name, false)
	expanded := camelBoundaryRe.ReplaceAllStringFunc(cleaned, func(m string) string {
		sub := camelBoundaryRe.FindStringSubmatch(m)
		if sub[1] != "" {
			return sub[1] + "_" + sub[2]
		}
		return sub[3] + "_" + sub[4]
	})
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

// IsSensitiveKey reports whether key matches sensitive terms across snake/kebab/camelCase.
func IsSensitiveKey(name string) bool {
	words := normalizeKeyWords(name)
	if len(words) == 0 {
		return false
	}
	if hasStrictSecretWord(words) {
		return true
	}
	hasAmbient := false
	for _, w := range words {
		if _, ok := ambientSensitiveWords[w]; ok {
			hasAmbient = true
			break
		}
	}
	if !hasAmbient {
		return false
	}
	if len(words) >= 2 {
		if _, ok := nonSecretMetadataSuffixes[words[len(words)-1]]; ok {
			return false
		}
	}
	return true
}

// ShouldMaskEntry reports whether a recorded key/value pair must be auto-redacted.
func ShouldMaskEntry(name string, value any) bool {
	if _, ok := unwrapMasked(value); ok {
		return true
	}
	if !IsSensitiveKey(name) {
		return false
	}
	words := normalizeKeyWords(name)
	if isNumericValue(value) && slices.Contains(words, "token") && !hasStrictSecretWord(words) {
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
	return scrubSecrets(text, secrets, true)
}

func scrubSecrets(text string, secrets map[string]struct{}, matchTruncated bool) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	ordered := slices.Collect(maps.Keys(secrets))
	slices.SortFunc(ordered, func(a, b string) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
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

func recordSecretText(raw string, sink map[string]struct{}) {
	addSecretCandidate(raw, sink)
	addSecretCandidate(StripUnsafeUnicode(raw, false), sink)
	quoted := strconv.Quote(raw)
	if len(quoted) >= 2 {
		addSecretCandidate(quoted[1:len(quoted)-1], sink)
	}
	if b, err := json.Marshal(raw, jsontext.EscapeForHTML(false)); err == nil && len(b) >= 2 {
		addSecretCandidate(string(b[1:len(b)-1]), sink)
	}
	if strings.ContainsAny(raw, "\r\n") {
		for line := range strings.SplitSeq(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
			addSecretCandidate(StripUnsafeUnicode(line, false), sink)
			if q := strconv.Quote(line); len(q) >= 2 {
				addSecretCandidate(q[1:len(q)-1], sink)
			}
		}
	}
}

// ScrubDSNCredentials replaces embedded URL/DSN userinfo credentials (scheme://user:pass@) with scheme://***@.
func ScrubDSNCredentials(text string) string {
	if !strings.Contains(text, "://") || !strings.Contains(text, "@") {
		return text
	}
	return dsnUserinfoRe.ReplaceAllString(text, "${1}"+RedactedPlaceholder+"@")
}

func extractDSNSecrets(raw string, sink map[string]struct{}) {
	if sink == nil || !strings.Contains(raw, "://") || !strings.Contains(raw, "@") {
		return
	}
	for _, match := range dsnUserinfoRe.FindAllStringSubmatch(raw, -1) {
		userinfo := match[2]
		if userinfo == "" || userinfo == RedactedPlaceholder {
			continue
		}
		recordSecretText(userinfo, sink)
		if _, pw, ok := strings.Cut(userinfo, ":"); ok && pw != "" && pw != RedactedPlaceholder {
			recordSecretText(pw, sink)
			if unescaped, err := url.PathUnescape(pw); err == nil && unescaped != pw {
				recordSecretText(unescaped, sink)
			}
		}
	}
}

func recordSecretString(raw string, sink map[string]struct{}) {
	recordSecretText(raw, sink)
	extractDSNSecrets(raw, sink)
}

func recordURLSecret(u *url.URL, sink map[string]struct{}) {
	if u == nil {
		return
	}
	recordSecretText(u.String(), sink)
	if u.User != nil {
		recordSecretText(u.User.String(), sink)
		if pw, ok := u.User.Password(); ok {
			recordSecretText(pw, sink)
		}
	}
}

func recordSecret(raw any, sink map[string]struct{}, depth int, budget *int) {
	if sink == nil || depth > MaxRecordDepth || raw == nil {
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
	if inner, ok := unwrapMasked(raw); ok {
		recordSecret(inner, sink, depth+1, budget)
		return
	}
	switch v := raw.(type) {
	case string:
		recordSecretString(v, sink)
	case []byte:
		recordSecretString(string(v), sink)
	case *url.URL:
		recordURLSecret(v, sink)
	case url.URL:
		recordURLSecret(&v, sink)
	case map[string]any:
		recordSecretMapAny(v, sink, depth+1, budget)
	case []any:
		recordSecretSliceAny(v, sink, depth+1, budget)
	default:
		recordSecretReflect(raw, sink, depth, budget)
	}
}

func recordSecretMapAny(m map[string]any, sink map[string]struct{}, depth int, budget *int) {
	for _, child := range m {
		if *budget <= 0 {
			return
		}
		recordSecret(child, sink, depth, budget)
	}
}

func recordSecretSliceAny(s []any, sink map[string]struct{}, depth int, budget *int) {
	for _, child := range s {
		if *budget <= 0 {
			return
		}
		recordSecret(child, sink, depth, budget)
	}
}

func recordSecretReflect(raw any, sink map[string]struct{}, depth int, budget *int) {
	rv := reflect.ValueOf(raw)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return
		}
		if s, ok := raw.(fmt.Stringer); ok {
			recordSecretString(s.String(), sink)
		}
		recordSecret(rv.Elem().Interface(), sink, depth+1, budget)
		return
	}
	if s, ok := raw.(fmt.Stringer); ok {
		recordSecretString(s.String(), sink)
	}
	switch rv.Kind() {
	case reflect.String:
		recordSecretString(rv.String(), sink)
	case reflect.Slice, reflect.Array:
		recordSecretSeq(rv, sink, depth+1, budget)
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() && *budget > 0 {
			recordSecret(iter.Value().Interface(), sink, depth+1, budget)
		}
	case reflect.Struct:
		for _, f := range rv.Fields() {
			if *budget <= 0 {
				break
			}
			if f.CanInterface() {
				recordSecret(f.Interface(), sink, depth+1, budget)
			}
		}
	}
}

func recordSecretSeq(rv reflect.Value, sink map[string]struct{}, depth int, budget *int) {
	if rv.Type().Elem().Kind() == reflect.Uint8 {
		buf := make([]byte, rv.Len())
		for i := range rv.Len() {
			if v := rv.Index(i).Uint(); v <= math.MaxUint8 {
				buf[i] = byte(v)
			}
		}
		recordSecretString(string(buf), sink)
		return
	}
	for i := range rv.Len() {
		if *budget <= 0 {
			return
		}
		recordSecret(rv.Index(i).Interface(), sink, depth, budget)
	}
}

// HarvestSecrets collects secrets from masked values and sensitive map entries up to a bounded node budget.
func HarvestSecrets(value any, sink map[string]struct{}, key string, depth int, budget *int) {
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

	if inner, isMasked := unwrapMasked(value); isMasked {
		recordSecret(inner, sink, depth, budget)
		return
	}
	if key != "" && ShouldMaskEntry(key, value) {
		recordSecret(value, sink, depth, budget)
		return
	}

	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.String:
		extractDSNSecrets(rv.String(), sink)
	case reflect.Pointer:
		if !rv.IsNil() {
			HarvestSecrets(rv.Elem().Interface(), sink, key, depth+1, budget)
		}
	case reflect.Map:
		harvestMapSecrets(rv, sink, depth+1, budget)
	case reflect.Slice, reflect.Array:
		harvestSeqSecrets(rv, sink, depth+1, budget)
	case reflect.Struct:
		harvestStructSecrets(rv, sink, depth+1, budget)
	}
}

func harvestMapSecrets(rv reflect.Value, sink map[string]struct{}, depth int, budget *int) {
	iter := rv.MapRange()
	for iter.Next() && *budget > 0 {
		childKey := ""
		if iter.Key().Kind() == reflect.String {
			childKey = iter.Key().String()
		}
		HarvestSecrets(iter.Value().Interface(), sink, childKey, depth, budget)
	}
}

func harvestSeqSecrets(rv reflect.Value, sink map[string]struct{}, depth int, budget *int) {
	for i := range rv.Len() {
		if *budget <= 0 {
			return
		}
		HarvestSecrets(rv.Index(i).Interface(), sink, "", depth, budget)
	}
}

func harvestStructSecrets(rv reflect.Value, sink map[string]struct{}, depth int, budget *int) {
	for sf, f := range rv.Fields() {
		if *budget <= 0 {
			return
		}
		if f.CanInterface() {
			HarvestSecrets(f.Interface(), sink, sf.Name, depth, budget)
		}
	}
}

// NormalizeValue converts deterministic Go values into JSON-safe normalized values.
// Defined scalar types are accepted; raw byte slices, arbitrary structs, pointers, funcs, and chans are rejected.
func NormalizeValue(value any, scrubber *PathScrubber, forceMask bool, sink map[string]struct{}, maxLen, depth int) (any, error) {
	if forceMask {
		recordSecret(value, sink, 0, nil)
		return RedactedPlaceholder, nil
	}
	if inner, ok := unwrapMasked(value); ok {
		recordSecret(inner, sink, 0, nil)
		return RedactedPlaceholder, nil
	}
	if value == nil {
		return nil, nil //nolint:nilnil // nil represents JSON null
	}

	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
		return int(rv.Int()), nil
	case reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint(), nil
	case reflect.Float32:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return strconv.FormatFloat(f, 'g', -1, 32), nil
		}
		return float32(f), nil
	case reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return strconv.FormatFloat(f, 'g', -1, 64), nil
		}
		return f, nil
	case reflect.String:
		s := rv.String()
		extractDSNSecrets(s, sink)
		return SanitizeSingleLine(s, scrubber, maxLen, nil), nil
	}

	if depth >= MaxRecordDepth {
		HarvestSecrets(value, sink, "", 0, nil)
		return TruncationMarker, nil
	}

	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		return normalizeSlice(value, rv, scrubber, sink, maxLen, depth)
	case reflect.Map:
		return normalizeMap(rv, scrubber, sink, maxLen, depth)
	default:
		return nil, fmt.Errorf("record accepts JSON-safe scalars, slices, or string-keyed maps, not %T; pass an explicit deterministic string instead", value)
	}
}

func normalizeSlice(value any, rv reflect.Value, scrubber *PathScrubber, sink map[string]struct{}, maxLen, depth int) (any, error) {
	if rv.Type().Elem().Kind() == reflect.Uint8 {
		return nil, fmt.Errorf("record does not accept raw %T; pass string(b) or claims.Mask(b) instead", value)
	}
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		return []any{}, nil
	}
	n := rv.Len()
	items := make([]any, 0, min(n, MaxCollectionItems+1))
	budget := MaxSecretHarvestNodes
	for i := range n {
		if i >= MaxCollectionItems {
			if i == MaxCollectionItems {
				items = append(items, TruncationMarker)
			}
			HarvestSecrets(rv.Index(i).Interface(), sink, "", 0, &budget)
			continue
		}
		elem, err := NormalizeValue(rv.Index(i).Interface(), scrubber, false, sink, maxLen, depth+1)
		if err != nil {
			return nil, err
		}
		items = append(items, elem)
	}
	return items, nil
}

func normalizeMap(rv reflect.Value, scrubber *PathScrubber, sink map[string]struct{}, maxLen, depth int) (any, error) {
	if rv.Type().Key().Kind() != reflect.String {
		return nil, fmt.Errorf("record map keys must be string, got %s", rv.Type().Key())
	}
	if rv.IsNil() {
		return map[string]any{}, nil
	}
	type kv struct {
		k string
		v any
	}
	pairs := make([]kv, 0, rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		pairs = append(pairs, kv{k: iter.Key().String(), v: iter.Value().Interface()})
	}
	slices.SortFunc(pairs, func(a, b kv) int {
		return cmp.Compare(a.k, b.k)
	})
	res := make(map[string]any, min(len(pairs), MaxCollectionItems+1))
	budget := MaxSecretHarvestNodes
	for i, pair := range pairs {
		if i >= MaxCollectionItems {
			if i == MaxCollectionItems {
				res["_truncated"] = TruncationMarker
			}
			HarvestSecrets(pair.v, sink, pair.k, 0, &budget)
			continue
		}
		cleanKey := SanitizeSingleLine(pair.k, scrubber, maxLen, nil)
		if ShouldMaskEntry(pair.k, pair.v) {
			recordSecret(pair.v, sink, 0, &budget)
			res[cleanKey] = RedactedPlaceholder
			continue
		}
		norm, err := NormalizeValue(pair.v, scrubber, false, sink, maxLen, depth+1)
		if err != nil {
			return nil, err
		}
		res[cleanKey] = norm
	}
	return res, nil
}

// ScrubJSONMap returns a new map with sorted, sanitized keys (max 128 bytes) and scrubbed values.
func ScrubJSONMap(in map[string]any, secrets map[string]struct{}, scrubber *PathScrubber, maxValLen int) map[string]any {
	out := make(map[string]any, len(in))
	for _, k := range slices.Sorted(maps.Keys(in)) {
		ck := SanitizeSingleLine(k, scrubber, 128, secrets)
		if ck == "" {
			continue
		}
		out[ck] = ScrubJSONValue(in[k], secrets, scrubber, maxValLen)
	}
	return out
}

// ScrubJSONValue recursively scrubs transient secrets and applies final length bounds to JSON values.
func ScrubJSONValue(value any, secrets map[string]struct{}, scrubber *PathScrubber, maxLen int) any {
	switch v := value.(type) {
	case string:
		return SanitizeSingleLine(v, scrubber, maxLen, secrets)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = ScrubJSONValue(item, secrets, scrubber, maxLen)
		}
		return out
	case map[string]any:
		return ScrubJSONMap(v, secrets, scrubber, maxLen)
	default:
		return value
	}
}
