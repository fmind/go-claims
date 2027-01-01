package sanitize

import (
	"cmp"
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
)

const maxJSONValueNodes = 512

var errSecretHarvestTruncated = errors.New("secret value exceeded secret-harvesting depth, node, byte, or line limit; pass individual secret values instead")

// NormalizeValue converts deterministic Go values into JSON-safe normalized values.
// Defined scalar types are accepted; raw byte slices, arbitrary structs, pointers, funcs, and chans are rejected.
func NormalizeValue(value any, scrubber *PathScrubber, forceMask bool, sink map[string]struct{}, maxLen int, unwrap MaskedUnwrapper) (any, error) {
	return convertValue(value, scrubber, forceMask, sink, maxLen, 0, unwrap)
}

func convertValue(value any, scrubber *PathScrubber, forceMask bool, sink map[string]struct{}, maxLen, depth int, unwrap MaskedUnwrapper) (any, error) {
	if forceMask {
		if RecordSecret(value, sink, unwrap) {
			return nil, errSecretHarvestTruncated
		}
		return RedactedPlaceholder, nil
	}
	if inner, ok := unwrapMasked(value, unwrap); ok {
		if RecordSecret(inner, sink, unwrap) {
			return nil, errSecretHarvestTruncated
		}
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
		if HarvestSecretsStrict(value, sink, "", unwrap) {
			return nil, errSecretHarvestTruncated
		}
		return TruncationMarker, nil
	}

	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		return normalizeSlice(value, rv, scrubber, sink, maxLen, depth, unwrap)
	case reflect.Map:
		return normalizeMap(rv, scrubber, sink, maxLen, depth, unwrap)
	default:
		return nil, errUnsupportedValueType(value)
	}
}

func normalizeSlice(value any, rv reflect.Value, scrubber *PathScrubber, sink map[string]struct{}, maxLen, depth int, unwrap MaskedUnwrapper) (any, error) {
	if rv.Type().Elem().Kind() == reflect.Uint8 {
		return nil, errRawByteSlice(value)
	}
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		return []any{}, nil
	}
	n := rv.Len()
	items := make([]any, 0, min(n, MaxCollectionItems+1))
	var tailWalker secretWalker
	var truncErr error
	for i := range n {
		if i >= MaxCollectionItems {
			if i == MaxCollectionItems {
				items = append(items, TruncationMarker)
				tailWalker = newStrictTailWalker(sink, unwrap)
			}
			item := rv.Index(i).Interface()
			if inner, isMasked := unwrapMasked(item, unwrap); isMasked {
				if RecordSecret(inner, sink, unwrap) {
					truncErr = errSecretHarvestTruncated
				}
				continue
			}
			if elemRV := rv.Index(i); elemRV.Kind() == reflect.String || (elemRV.Kind() == reflect.Interface && !elemRV.IsNil() && elemRV.Elem().Kind() == reflect.String) {
				s := elemRV
				if s.Kind() == reflect.Interface {
					s = s.Elem()
				}
				if extractDSNSecrets(s.String(), sink) {
					truncErr = errSecretHarvestTruncated
				}
				continue
			}
			tailWalker.walk(item, "", 0, false)
			if *tailWalker.secretTruncated {
				truncErr = errSecretHarvestTruncated
			}
			continue
		}
		elem, err := convertValue(rv.Index(i).Interface(), scrubber, false, sink, maxLen, depth+1, unwrap)
		if err != nil {
			if errors.Is(err, errSecretHarvestTruncated) {
				truncErr = err
				continue
			}
			return nil, err
		}
		items = append(items, elem)
	}
	if truncErr != nil {
		return nil, truncErr
	}
	return items, nil
}

func normalizeMap(rv reflect.Value, scrubber *PathScrubber, sink map[string]struct{}, maxLen, depth int, unwrap MaskedUnwrapper) (any, error) {
	if rv.Type().Key().Kind() != reflect.String {
		return nil, errNonStringMapKey(rv.Type().Key())
	}
	if rv.IsNil() {
		return map[string]any{}, nil //allow:dynamic-map scrubs arbitrary JSON object values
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
	res := make(map[string]any, min(len(pairs), MaxCollectionItems+1)) //allow:dynamic-map scrubs arbitrary JSON object values
	var tailWalker secretWalker
	var truncErr error
	for i, pair := range pairs {
		unclippedKey := StripHTMLComments(StripUnsafeUnicode(pair.k, false))
		clippedKey := SanitizeSingleLine(unclippedKey, scrubber, MaxKeyLen, nil)
		isSensitive := ShouldMaskEntry(pair.k, pair.v, unwrap) ||
			ShouldMaskEntry(unclippedKey, pair.v, unwrap) ||
			ShouldMaskEntry(clippedKey, pair.v, unwrap)
		if i >= MaxCollectionItems {
			if i == MaxCollectionItems {
				res["_truncated"] = TruncationMarker
				tailWalker = newStrictTailWalker(sink, unwrap)
			}
			if isSensitive {
				if RecordSecret(pair.v, sink, unwrap) {
					truncErr = errSecretHarvestTruncated
				}
				continue
			}
			if valRV := reflect.ValueOf(pair.v); valRV.IsValid() && valRV.Kind() == reflect.String {
				if extractDSNSecrets(valRV.String(), sink) {
					truncErr = errSecretHarvestTruncated
				}
				continue
			}
			tailWalker.walk(pair.v, unclippedKey, 0, false)
			if *tailWalker.secretTruncated {
				truncErr = errSecretHarvestTruncated
			}
			continue
		}
		cleanKey := SanitizeSingleLine(unclippedKey, scrubber, maxLen, nil)
		if isSensitive {
			if RecordSecret(pair.v, sink, unwrap) {
				truncErr = errSecretHarvestTruncated
			}
			res[cleanKey] = RedactedPlaceholder
			continue
		}
		norm, err := convertValue(pair.v, scrubber, false, sink, maxLen, depth+1, unwrap)
		if err != nil {
			if errors.Is(err, errSecretHarvestTruncated) {
				truncErr = err
				continue
			}
			return nil, err
		}
		res[cleanKey] = norm
	}
	if truncErr != nil {
		return nil, truncErr
	}
	return res, nil
}

// ScrubJSONMap returns a new map with sorted, sanitized keys (max 128 bytes) and scrubbed values,
// enforcing MaxCollectionItems, MaxRecordDepth, and composite node bounds.
func ScrubJSONMap(in map[string]any, secrets map[string]struct{}, scrubber *PathScrubber, maxValLen int) map[string]any { //allow:dynamic-map scrubs arbitrary JSON object values
	ordered := prepareOrderedSecrets(secrets, scrubber)
	budget := maxJSONValueNodes
	return scrubJSONMapDepth(in, ordered, scrubber, maxValLen, 0, &budget)
}

func scrubJSONMapDepth(in map[string]any, ordered []string, scrubber *PathScrubber, maxValLen, depth int, budget *int) map[string]any { //allow:dynamic-map scrubs arbitrary JSON object values
	keys := slices.Sorted(maps.Keys(in))
	out := make(map[string]any, min(len(keys), MaxCollectionItems+1)) //allow:dynamic-map scrubs arbitrary JSON object values
	nonTrunc := 0
	truncated := false
	for _, k := range keys {
		if k == "_truncated" && in[k] == TruncationMarker {
			out["_truncated"] = TruncationMarker
			continue
		}
		if nonTrunc >= MaxCollectionItems || *budget <= 0 {
			truncated = true
			break
		}
		unclippedKey := StripHTMLComments(StripUnsafeUnicode(k, false))
		ck := sanitizeSingleLineOrdered(unclippedKey, scrubber, MaxKeyLen, ordered)
		if ck == "" {
			continue
		}
		*budget--
		if ShouldMaskEntry(k, in[k], nil) || ShouldMaskEntry(unclippedKey, in[k], nil) || ShouldMaskEntry(ck, in[k], nil) {
			out[ck] = RedactedPlaceholder
		} else {
			out[ck] = scrubJSONValueDepth(in[k], ordered, scrubber, maxValLen, depth+1, budget)
		}
		nonTrunc++
	}
	if truncated {
		out["_truncated"] = TruncationMarker
	}
	return out
}

// ScrubJSONValue recursively scrubs transient secrets and applies final length, collection, depth, and node bounds to JSON values.
func ScrubJSONValue(value any, secrets map[string]struct{}, scrubber *PathScrubber, maxLen int) any {
	ordered := prepareOrderedSecrets(secrets, scrubber)
	budget := maxJSONValueNodes
	return scrubJSONValueDepth(value, ordered, scrubber, maxLen, 0, &budget)
}

func scrubJSONValueDepth(value any, ordered []string, scrubber *PathScrubber, maxLen, depth int, budget *int) any {
	switch v := value.(type) {
	case string:
		return sanitizeSingleLineOrdered(StripHTMLComments(StripUnsafeUnicode(v, false)), scrubber, maxLen, ordered)
	case []any:
		if depth >= MaxRecordDepth || *budget <= 0 {
			return TruncationMarker
		}
		if len(v) > MaxCollectionItems {
			return scrubJSONSlice(v[:MaxCollectionItems], true, ordered, scrubber, maxLen, depth, budget)
		}
		return scrubJSONSlice(v, false, ordered, scrubber, maxLen, depth, budget)
	case map[string]any: //allow:dynamic-map scrubs arbitrary JSON object values
		if depth >= MaxRecordDepth || *budget <= 0 {
			return TruncationMarker
		}
		return scrubJSONMapDepth(v, ordered, scrubber, maxLen, depth, budget)
	default:
		return value
	}
}

func scrubJSONSlice(items []any, truncated bool, ordered []string, scrubber *PathScrubber, maxLen, depth int, budget *int) []any {
	out := make([]any, 0, len(items)+1)
	for _, item := range items {
		if *budget <= 0 {
			truncated = true
			break
		}
		*budget--
		out = append(out, scrubJSONValueDepth(item, ordered, scrubber, maxLen, depth+1, budget))
	}
	if truncated {
		out = append(out, TruncationMarker)
	}
	return out
}
