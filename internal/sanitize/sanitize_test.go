package sanitize_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"path"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/fmind/go-claims/internal/sanitize"
)

type testMasked struct{ raw any }

type unrelatedRaw struct{ val any }

func (u unrelatedRaw) Raw() any { return u.val }

func unwrapTestMasked(v any) (any, bool) {
	switch m := v.(type) {
	case testMasked:
		return m.raw, true
	case *testMasked:
		if m == nil {
			return nil, true
		}
		return m.raw, true
	default:
		return nil, false
	}
}

func TestIsSensitiveKeyAndShouldMaskEntry(t *testing.T) {
	t.Parallel()

	cases := []struct {
		key       string
		val       any
		sensitive bool
		mask      bool
	}{
		{key: "password", val: "synth-pass", sensitive: true, mask: true},
		{key: "api_key", val: "synth-val", sensitive: true, mask: true},
		{key: "apiKey", val: "synth-val", sensitive: true, mask: true},
		{key: "client-secret", val: "synth-val", sensitive: true, mask: true},
		{key: "authToken", val: "synth-val", sensitive: true, mask: true},
		{key: "session_token", val: "synth-val", sensitive: true, mask: true},
		{key: "token_count", val: 120, sensitive: false, mask: false},
		{key: "auth_method", val: "oidc", sensitive: false, mask: false},
		{key: "auth_status", val: "active", sensitive: false, mask: false},
		{key: "session_status", val: "valid", sensitive: false, mask: false},
		{key: "token_status", val: "expired", sensitive: false, mask: false},
		{key: "session_timeout", val: "synth-val", sensitive: true, mask: true},
		{key: "prompt_tokens", val: 42, sensitive: true, mask: false},
		{key: "password_count", val: 2, sensitive: true, mask: true},
		{key: "role", val: "editor", sensitive: false, mask: false},
		{key: "note", val: testMasked{raw: "synth-secret-123"}, sensitive: false, mask: true},
		{key: "note", val: unrelatedRaw{val: "plain-visible"}, sensitive: false, mask: false},
	}

	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()
			if got := sanitize.IsSensitiveKey(tc.key); got != tc.sensitive {
				t.Errorf("IsSensitiveKey(%q) = %v, want %v", tc.key, got, tc.sensitive)
			}
			if got := sanitize.ShouldMaskEntry(tc.key, tc.val, unwrapTestMasked); got != tc.mask {
				t.Errorf("ShouldMaskEntry(%q, %T) = %v, want %v", tc.key, tc.val, got, tc.mask)
			}
		})
	}
}

func TestStripUnsafeUnicodeAndHTMLComments(t *testing.T) {
	t.Parallel()

	raw := "\x1b[31mred\x1b[0m\u200b\u202ehi\r\nline\u2028two"
	if !sanitize.HasUnsafeUnicode(raw) {
		t.Fatal("expected HasUnsafeUnicode to return true")
	}
	gotSingle := sanitize.StripUnsafeUnicode(raw, false)
	if gotSingle != "redhi line two" {
		t.Errorf("StripUnsafeUnicode(single) = %q, want %q", gotSingle, "redhi line two")
	}
	gotMulti := sanitize.StripUnsafeUnicode(raw, true)
	if gotMulti != "redhi\nline\ntwo" {
		t.Errorf("StripUnsafeUnicode(multi) = %q, want %q", gotMulti, "redhi\nline\ntwo")
	}

	nested := "a<!<!--x-->--b-->c<!--d"
	if got := sanitize.StripHTMLComments(nested); got != "ac" {
		t.Errorf("StripHTMLComments(%q) = %q, want %q", nested, got, "ac")
	}
}

func TestPathScrubber(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{
		RepoRoot: "/work/repo",
		HomeDir:  "/home/ada",
		TempDirs: []string{"/tmp/TestFoo123/001", "/tmp"},
	})

	cases := []struct {
		in   string
		want string
	}{
		{in: "open /work/repo/claims/README.md", want: "open claims/README.md"},
		{in: "root is /work/repo", want: "root is ."},
		{in: "sibling /work/repo-other/file", want: "sibling /work/repo-other/file"},
		{in: "cfg /home/ada/.config/app", want: "cfg ~/.config/app"},
		{in: "home /home/ada", want: "home ~"},
		{in: "tmp /tmp/TestFoo123/001/out.txt", want: "tmp <tmp>/out.txt"},
		{in: "base /tmp/file.txt", want: "base <tmp>/file.txt"},
	}

	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			if got := scrubber.Scrub(tc.in); got != tc.want {
				t.Errorf("Scrub(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestScrubSecretsAndTruncatedPrefix(t *testing.T) {
	t.Parallel()

	longSecret := "synth-very-long-secret-token-abcdef123456"
	secrets := map[string]struct{}{
		longSecret: {},
		"short":    {},
		"abc":      {}, // below MinTransientSecretLen (4)
	}

	in := "seen short and abc and " + longSecret[:20] + sanitize.TruncationMarker
	got := sanitize.ScrubSecrets(in, secrets)
	want := "seen *** and abc and ***" + sanitize.TruncationMarker
	if got != want {
		t.Errorf("ScrubSecrets() = %q, want %q", got, want)
	}
}

func TestNormalizeValueAndHarvestPastCap(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	secrets := make(map[string]struct{})

	// Arbitrary struct is rejected.
	type opaque struct{ X int }
	if _, err := sanitize.NormalizeValue(opaque{X: 1}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err == nil {
		t.Fatal("expected NormalizeValue to reject arbitrary struct")
	}

	// Non-finite float becomes string.
	nanVal, err := sanitize.NormalizeValue(math.NaN(), scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked)
	if err != nil {
		t.Fatalf("unexpected error for NaN: %v", err)
	}
	if nanVal != "NaN" {
		t.Errorf("NaN normalized to %#v, want \"NaN\"", nanVal)
	}

	// Collection past cap still harvests secrets.
	big := make([]any, 0, sanitize.MaxCollectionItems+2)
	for range sanitize.MaxCollectionItems + 1 {
		big = append(big, "ok")
	}
	pastCapSecret := "synth-past-cap-secret-7890"
	big = append(big, testMasked{raw: pastCapSecret})

	norm, err := sanitize.NormalizeValue(big, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked)
	if err != nil {
		t.Fatalf("NormalizeValue(big) unexpected error: %v", err)
	}
	list, ok := norm.([]any)
	if !ok {
		t.Fatalf("expected []any, got %T", norm)
	}
	if len(list) != sanitize.MaxCollectionItems+1 {
		t.Fatalf("len(list) = %d, want %d", len(list), sanitize.MaxCollectionItems+1)
	}
	if list[sanitize.MaxCollectionItems] != sanitize.TruncationMarker {
		t.Errorf("last item = %#v, want %q", list[sanitize.MaxCollectionItems], sanitize.TruncationMarker)
	}
	if _, ok := secrets[pastCapSecret]; !ok {
		t.Errorf("expected past-cap secret %q to be harvested", pastCapSecret)
	}

	// Map keys sorted and sensitive values redacted.
	pwKey := "password"
	pwVal := "synth-" + "map-val"
	gotMap, err := sanitize.NormalizeValue(map[string]any{
		pwKey:  pwVal,
		"role": "viewer",
	}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked)
	if err != nil {
		t.Fatalf("NormalizeValue(map) unexpected error: %v", err)
	}
	wantMap := map[string]any{
		pwKey:  sanitize.RedactedPlaceholder,
		"role": "viewer",
	}
	if !reflect.DeepEqual(wantMap, gotMap) {
		t.Errorf("normalized map mismatch: got %#v, want %#v", gotMap, wantMap)
	}
	if _, ok := secrets[pwVal]; !ok {
		t.Error("expected sensitive map value to be harvested")
	}
}

func TestHarvestTypedSecretsAndNamedScalars(t *testing.T) {
	t.Parallel()

	type APIKey string
	type TokenBytes []byte
	type Role string
	type Code int
	type Flag bool

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})

	keySecret := APIKey("synth-typed-key-11111")
	byteSecret := TokenBytes("synth-typed-bytes-22222")
	ptrSecret := "synth-ptr-secret-33333"
	dsn, err := url.Parse("https://user:synth-dsn-secret-44444@db.example/app")
	if err != nil {
		t.Fatal(err)
	}

	secrets := make(map[string]struct{})
	for _, tc := range []struct {
		name string
		val  any
		want string
	}{
		{name: "defined string", val: keySecret, want: string(keySecret)},
		{name: "defined byte slice", val: byteSecret, want: string(byteSecret)},
		{name: "pointer to string", val: &ptrSecret, want: ptrSecret},
		{name: "url Stringer", val: dsn, want: "synth-dsn-secret-44444"},
		{name: "string DSN password", val: "postgres://user:synth-str-dsn-44444@db.example/app?sslmode=require", want: "synth-str-dsn-44444"},
		{name: "byte slice DSN password", val: []byte("https://svc:synth-bytes-dsn-55555@api.example/v1"), want: "synth-bytes-dsn-55555"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			localSecrets := make(map[string]struct{})
			norm, err := sanitize.NormalizeValue(testMasked{raw: tc.val}, scrubber, false, localSecrets, sanitize.MaxStringLen, unwrapTestMasked)
			if err != nil {
				t.Fatalf("NormalizeValue(testMasked{%s}) error: %v", tc.name, err)
			}
			if norm != sanitize.RedactedPlaceholder {
				t.Fatalf("got %#v, want %q", norm, sanitize.RedactedPlaceholder)
			}
			scrubbed := sanitize.ScrubSecrets("leaked "+tc.want, localSecrets)
			if strings.Contains(scrubbed, tc.want) {
				t.Fatalf("secret for %s leaked after harvesting: %q", tc.name, scrubbed)
			}
		})
	}

	// Defined scalar types normalize cleanly.
	if got, err := sanitize.NormalizeValue(Role("admin"), scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil || got != "admin" {
		t.Fatalf("Role normalization got (%#v, %v), want (\"admin\", nil)", got, err)
	}
	if got, err := sanitize.NormalizeValue(Code(201), scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil || got != int64(201) && got != 201 {
		t.Fatalf("Code normalization got (%#v, %v), want (201, nil)", got, err)
	}
	if got, err := sanitize.NormalizeValue(Flag(true), scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
		t.Fatalf("Flag normalization err = %v", err)
	} else if b, ok := got.(bool); !ok || !b {
		t.Fatalf("Flag normalization got %#v, want true", got)
	}

	// Unmasked []byte is rejected with an explicit hint.
	if _, err := sanitize.NormalizeValue([]byte("raw-bytes"), scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err == nil {
		t.Fatal("expected unmasked []byte to be rejected")
	}

	// Masked []byte still succeeds and harvests its secret.
	rawSecret := []byte("synth-masked-bytes-55555")
	if got, err := sanitize.NormalizeValue(testMasked{raw: rawSecret}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil || got != sanitize.RedactedPlaceholder {
		t.Fatalf("testMasked{[]byte} got (%#v, %v)", got, err)
	}
	if scrubbed := sanitize.ScrubSecrets("seen "+string(rawSecret), secrets); strings.Contains(scrubbed, string(rawSecret)) {
		t.Fatalf("masked []byte secret leaked: %q", scrubbed)
	}

	// Struct fields under MaskedValueOf are harvested cleanly under the node budget.
	type creds struct {
		Password string
		hidden   string
	}
	structSecret := "synth-struct-secret-66778"
	if got, err := sanitize.NormalizeValue(testMasked{raw: creds{Password: structSecret, hidden: "ignored"}}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil || got != sanitize.RedactedPlaceholder {
		t.Fatalf("testMasked{struct} got (%#v, %v)", got, err)
	}
	if scrubbed := sanitize.ScrubSecrets("leak "+structSecret, secrets); strings.Contains(scrubbed, structSecret) {
		t.Fatalf("masked struct secret leaked: %q", scrubbed)
	}
}

func TestScrubJSONValueDeterministicOnCollidingKeys(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	secrets := map[string]struct{}{
		"synth-sec-alpha-1111": {},
		"synth-sec-bravo-2222": {},
	}
	input := map[string]any{
		"k-synth-sec-alpha-1111": "from-alpha",
		"k-synth-sec-bravo-2222": "from-bravo",
		"\u200b":                 "empty-after-strip",
	}

	first := sanitize.ScrubJSONValue(input, secrets, scrubber, sanitize.MaxStringLen)
	firstMap, ok := first.(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any, got %T", first)
	}
	if _, hasEmpty := firstMap[""]; hasEmpty {
		t.Fatalf("ScrubJSONValue retained empty key: %#v", firstMap)
	}
	for range 40 {
		got := sanitize.ScrubJSONValue(input, secrets, scrubber, sanitize.MaxStringLen)
		if !reflect.DeepEqual(first, got) {
			t.Fatalf("ScrubJSONValue nondeterministic on colliding keys: got %#v, first %#v", got, first)
		}
	}
}

func TestStripHTMLCommentsLinearOnNestedInput(t *testing.T) {
	t.Parallel()

	deep := strings.Repeat("<!-", 2000) + "<!--a-->" + strings.Repeat("-x-->", 2000)
	got := sanitize.StripHTMLComments(deep)
	if strings.Contains(got, "<!--") {
		t.Fatalf("unneutralized comment opener remained in output (len=%d)", len(got))
	}
}

func TestRecordSecretBudgetCapsLargeMaskedSlice(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	items := make([]string, sanitize.MaxSecretHarvestNodes+100)
	for i := range items {
		items[i] = "synth-item-" + strings.Repeat("x", 10) + string(rune('a'+(i%26))) + string(rune('0'+(i%10)))
	}
	secrets := make(map[string]struct{})
	if _, err := sanitize.NormalizeValue(testMasked{raw: items}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err == nil || !strings.Contains(err.Error(), "exceeded secret-harvesting") {
		t.Fatalf("NormalizeValue(oversized masked slice) err = %v, want fail-closed secret-harvesting limit error", err)
	}
	if len(secrets) > sanitize.MaxSecretHarvestNodes*4 {
		t.Fatalf("secrets map exceeded bounded budget: got %d entries", len(secrets))
	}
}

func TestPathScrubberAddTempDirConcurrent(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	var wg sync.WaitGroup
	for i := range 8 {
		dir := t.TempDir()
		wg.Add(2)
		go func() {
			defer wg.Done()
			scrubber.AddTempDir(dir)
		}()
		go func(idx int) {
			defer wg.Done()
			_ = scrubber.Scrub(dir + "/out-" + string(rune('a'+idx)) + ".txt")
		}(i)
	}
	wg.Wait()
	finalDir := t.TempDir()
	scrubber.AddTempDir(finalDir)
	if got := scrubber.Scrub(finalDir + "/file.txt"); got != "<tmp>/file.txt" {
		t.Fatalf("Scrub(AddTempDir) = %q, want %q", got, "<tmp>/file.txt")
	}
}

func TestClipUTF8RespectsRuneBoundaries(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		in     string
		maxLen int
	}{
		{name: "em dash", in: "ab—cd", maxLen: 4},
		{name: "accented", in: "café!", maxLen: 4},
		{name: "emoji", in: "hi🚀end", maxLen: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := sanitize.ClipUTF8(tc.in, tc.maxLen)
			if len(got) > tc.maxLen || !utf8.ValidString(got) {
				t.Fatalf("ClipUTF8(%q, %d) = %q (len=%d, valid=%v)", tc.in, tc.maxLen, got, len(got), utf8.ValidString(got))
			}
		})
	}
}

func TestDeriveModuleSlugAndClaimID(t *testing.T) {
	t.Parallel()

	slugCases := []struct {
		file    string
		want    string
		wantErr bool
	}{
		{file: "acceptance_reporting_test.go", want: "acceptance-reporting"},
		{file: "auth_claims_test.go", want: "auth"},
		{file: "auth_test.go", want: "auth"},
		{file: "claim_auth_test.go", want: "auth"},
		{file: "claim_lifecycle_test.go", want: "lifecycle"},
		{file: "claim_context_test.go", wantErr: true},
		{file: "context_test.go", wantErr: true},
		{file: "index_test.go", wantErr: true},
		{file: "readme_test.go", wantErr: true},
	}

	for _, tc := range slugCases {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()
			got, err := sanitize.DeriveModuleSlug(tc.file)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("DeriveModuleSlug(%q) expected error, got %q", tc.file, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("DeriveModuleSlug(%q) unexpected error: %v", tc.file, err)
			}
			if got != tc.want {
				t.Errorf("DeriveModuleSlug(%q) = %q, want %q", tc.file, got, tc.want)
			}
		})
	}

	idCases := []struct {
		slug    string
		section string
		fn      string
		want    string
	}{
		{slug: "auth", section: "", fn: "TestAuthLogin", want: "AUTH-LOGIN"},
		{slug: "auth", section: "RoleHierarchy", fn: "TestRoleInheritance", want: "AUTH-ROLE-HIERARCHY-ROLE-INHERITANCE"},
		{slug: "reporting", section: "", fn: "TestPairedReports", want: "REPORTING-PAIRED-REPORTS"},
	}

	for _, tc := range idCases {
		t.Run(tc.want, func(t *testing.T) {
			t.Parallel()
			got, err := sanitize.DeriveClaimID(tc.slug, tc.section, tc.fn)
			if err != nil {
				t.Fatalf("DeriveClaimID() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("DeriveClaimID(%q, %q, %q) = %q, want %q", tc.slug, tc.section, tc.fn, got, tc.want)
			}
		})
	}
}

func TestScrubDSNCredentialsAndHarvestStrings(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})

	scrubCases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "postgres user and pass",
			in:   "connect postgres://app:s3cr3tPass@db.example:5432/prod?sslmode=require",
			want: "connect postgres://***@db.example:5432/prod?sslmode=require",
		},
		{
			name: "redis empty user",
			in:   "redis://" + ":s3cr3tPass" + "@cache:6379/0",
			want: "redis://***@cache:6379/0",
		},
		{
			name: "https token userinfo",
			in:   "https://tok1234@api.example.com/v1",
			want: "https://***@api.example.com/v1",
		},
		{
			name: "at sign inside password",
			in:   "postgres://u:p@ssword@host/db",
			want: "postgres://***@host/db",
		},
		{
			name: "plain email untouched",
			in:   "contact alice@example.com for access",
			want: "contact alice@example.com for access",
		},
		{
			name: "mailto untouched",
			in:   "mailto:alice@example.com",
			want: "mailto:alice@example.com",
		},
		{
			name: "at sign in path untouched",
			in:   "https://example.com/alice@example.com",
			want: "https://example.com/alice@example.com",
		},
		{
			name: "at sign in query untouched",
			in:   "https://example.com?email=alice@example.com",
			want: "https://example.com?email=alice@example.com",
		},
		{
			name: "at sign in fragment untouched",
			in:   "https://example.com#alice@example.com",
			want: "https://example.com#alice@example.com",
		},
	}

	for _, tc := range scrubCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := sanitize.ScrubTextMultiline(tc.in, scrubber, nil)
			if got != tc.want {
				t.Errorf("ScrubTextMultiline(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	t.Run("harvests DSN from plain string", func(t *testing.T) {
		t.Parallel()
		secrets := make(map[string]struct{})
		sanitize.HarvestSecrets("postgres://app:synth-plain-dsn-9182@db.example/prod", secrets, "", unwrapTestMasked)
		if got := sanitize.ScrubSecrets("err synth-plain-dsn-9182", secrets); strings.Contains(got, "synth-plain-dsn-9182") {
			t.Fatalf("DSN password not harvested from string: %q", got)
		}
	})

	t.Run("harvests nested masked value from struct field", func(t *testing.T) {
		t.Parallel()
		type payload struct {
			Secret testMasked
			Note   string
		}
		secrets := make(map[string]struct{})
		sanitize.HarvestSecrets(payload{
			Secret: testMasked{raw: "synth-struct-harvest-4411"},
			Note:   "redis://" + ":synth-struct-dsn-5522" + "@cache:6379/0",
		}, secrets, "", unwrapTestMasked)
		for _, leaked := range []string{"synth-struct-harvest-4411", "synth-struct-dsn-5522"} {
			if got := sanitize.ScrubSecrets("leak "+leaked, secrets); strings.Contains(got, leaked) {
				t.Fatalf("secret %q not harvested from struct: %q", leaked, got)
			}
		}
	})

	t.Run("normalize value harvests DSN from non-sensitive key", func(t *testing.T) {
		t.Parallel()
		secrets := make(map[string]struct{})
		got, err := sanitize.NormalizeValue("postgres://app:synth-norm-dsn-7733@db.example/prod", scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked)
		if err != nil {
			t.Fatalf("NormalizeValue error: %v", err)
		}
		s, _ := got.(string)
		if strings.Contains(s, "synth-norm-dsn-7733") {
			t.Fatalf("NormalizeValue leaked DSN password: %q", s)
		}
		if scrubbed := sanitize.ScrubSecrets("err synth-norm-dsn-7733", secrets); strings.Contains(scrubbed, "synth-norm-dsn-7733") {
			t.Fatalf("NormalizeValue did not harvest DSN password: %q", scrubbed)
		}
	})
}

func FuzzStripUnsafeUnicode(f *testing.F) {
	f.Add("hello")
	f.Add("\x1b[31mred\x1b[0m\u200b\u202e\r\n")
	f.Add("\x00\x07\t\u2028\u2029")
	f.Fuzz(func(t *testing.T, s string) {
		out := sanitize.StripUnsafeUnicode(s, false)
		if strings.ContainsRune(out, '\x1b') {
			t.Fatalf("ESC leaked in %q", out)
		}
		if strings.ContainsAny(out, "\r\n") {
			t.Fatalf("newline leaked in single-line output %q", out)
		}
	})
}

func FuzzIsSensitiveKey(f *testing.F) {
	f.Add("api_key")
	f.Add("authToken")
	f.Add("token_count")
	f.Add("client-secret-2")
	f.Fuzz(func(t *testing.T, key string) {
		// Ensure no panic and determinism across repeated calls.
		a := sanitize.IsSensitiveKey(key)
		b := sanitize.IsSensitiveKey(key)
		if a != b {
			t.Fatalf("non-deterministic IsSensitiveKey(%q)", key)
		}
	})
}

func FuzzScrubSecrets(f *testing.F) {
	f.Add("text with synth-secret-1234", "synth-secret-1234")
	f.Add("prefix synth-very-long-se... [truncated]", "synth-very-long-secret-token-1234")
	f.Fuzz(func(t *testing.T, text, secret string) {
		if strings.Contains(secret, "*") {
			t.Skip()
		}
		secrets := map[string]struct{}{secret: {}}
		out := sanitize.ScrubSecrets(text, secrets)
		if len(secret) >= sanitize.MinTransientSecretLen && strings.Contains(out, secret) {
			t.Fatalf("secret %q leaked in %q", secret, out)
		}
	})
}

func TestPathScrubberCloneIsolation(t *testing.T) {
	t.Parallel()

	orig := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	clone := orig.Clone()
	clone.AddTempDir("/work/cloned-tmp")

	sample := "open /work/cloned-tmp/out.txt"
	if got := clone.Scrub(sample); got != "open <tmp>/out.txt" {
		t.Errorf("clone.Scrub = %q, want %q", got, "open <tmp>/out.txt")
	}
	if got := orig.Scrub(sample); got != sample {
		t.Errorf("orig.Scrub mutated by clone: got %q, want %q", got, sample)
	}
}

func TestHarvestSecretsMaskedCollections(t *testing.T) {
	t.Parallel()

	mapSec := "synth-map-sec-1111"
	sliceSec := "synth-slice-sec-2222"
	secrets := make(map[string]struct{})
	sanitize.HarvestSecrets(testMasked{raw: map[string]any{"k": mapSec}}, secrets, "", unwrapTestMasked)
	sanitize.HarvestSecrets(testMasked{raw: []any{sliceSec}}, secrets, "", unwrapTestMasked)

	if _, ok := secrets[mapSec]; !ok {
		t.Errorf("missing harvested map secret %q", mapSec)
	}
	if _, ok := secrets[sliceSec]; !ok {
		t.Errorf("missing harvested slice secret %q", sliceSec)
	}
}

func TestTextSanitizeHelpers(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})

	t.Run("StripCodeSpanUnsafe", func(t *testing.T) {
		t.Parallel()
		got := sanitize.StripCodeSpanUnsafe("\x1b[31mhi\x1b[0m  there\n\u202e!")
		if got != "hi  there !" {
			t.Errorf("StripCodeSpanUnsafe = %q, want %q", got, "hi  there !")
		}
	})

	t.Run("SanitizeHeadingText", func(t *testing.T) {
		t.Parallel()
		dsn := "postgres://" + "app:" + "synth-heading-pw-42@db.example/prod"
		raw := "  \x1b[1mTitle\x1b[0m <!-- hidden --> " + dsn + "  "
		got := sanitize.SanitizeHeadingText(raw, scrubber, sanitize.MaxStringLen)
		if got != "Title  postgres://***@db.example/prod" {
			t.Errorf("SanitizeHeadingText = %q, want %q", got, "Title  postgres://***@db.example/prod")
		}
	})

	t.Run("SanitizeDocstring", func(t *testing.T) {
		t.Parallel()
		dsn := "postgres://" + "app:" + "synth-doc-pw-42@db.example/prod"
		raw := "Line 1 <!-- drop -->\n\n\n\nLine 2 " + dsn + "\x1b[0m"
		got := sanitize.SanitizeDocstring(raw, scrubber)
		want := "Line 1 \n\nLine 2 postgres://***@db.example/prod"
		if got != want {
			t.Errorf("SanitizeDocstring = %q, want %q", got, want)
		}
	})
}

func TestNormalizeValueNonFiniteFloats(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{})
	cases := []struct {
		name string
		in   any
		want string
	}{
		{name: "float32 NaN", in: float32(math.NaN()), want: "NaN"},
		{name: "float32 +Inf", in: float32(math.Inf(1)), want: "+Inf"},
		{name: "float32 -Inf", in: float32(math.Inf(-1)), want: "-Inf"},
		{name: "float64 NaN", in: math.NaN(), want: "NaN"},
		{name: "float64 +Inf", in: math.Inf(1), want: "+Inf"},
		{name: "float64 -Inf", in: math.Inf(-1), want: "-Inf"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := sanitize.NormalizeValue(tc.in, scrubber, false, nil, sanitize.MaxStringLen, unwrapTestMasked)
			if err != nil {
				t.Fatalf("NormalizeValue(%v) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("NormalizeValue(%v) = %#v, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestHarvestSecretsPointersStructsAndBudget(t *testing.T) {
	t.Parallel()

	type holder struct {
		DSN        *string
		NilPtr     *string
		Masked     testMasked
		Slice      []any
		unexported string
	}

	dsn := "postgres://" + "app:" + "synth-ptr-dsn-111@db.example/prod"
	h := holder{
		DSN:        &dsn,
		NilPtr:     nil,
		Masked:     testMasked{raw: "synth-struct-mask-222"},
		Slice:      []any{testMasked{raw: "synth-slice-mask-333"}},
		unexported: "ignored",
	}

	secrets := make(map[string]struct{})
	sanitize.HarvestSecrets(&h, secrets, "", unwrapTestMasked)
	for _, want := range []string{"synth-ptr-dsn-111", "synth-struct-mask-222", "synth-slice-mask-333"} {
		if _, ok := secrets[want]; !ok {
			t.Errorf("expected harvested secret %q, got %v", want, secrets)
		}
	}

	// Verify the internal harvest node budget stops scanning past MaxSecretHarvestNodes.
	filler := make([]any, 0, sanitize.MaxSecretHarvestNodes+11)
	for range sanitize.MaxSecretHarvestNodes + 10 {
		filler = append(filler, "ok")
	}
	filler = append(filler, testMasked{raw: "synth-past-budget-999"})
	bounded := make(map[string]struct{})
	sanitize.HarvestSecrets(filler, bounded, "", unwrapTestMasked)
	if _, leaked := bounded["synth-past-budget-999"]; leaked {
		t.Errorf("expected budget cap to stop before index %d, got %v", len(filler)-1, bounded)
	}
}

func TestNormalizeValueDepthTruncationAndOverflowHarvestSecrets(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{})
	wrap := func(levels int, leaf any) any {
		cur := leaf
		for range levels {
			cur = []any{cur}
		}
		return cur
	}
	unwrapAt := func(levels int, val any) any {
		cur := val
		for range levels {
			sl, ok := cur.([]any)
			if !ok || len(sl) != 1 {
				t.Fatalf("unexpected wrapped value at depth %d: %#v", levels, cur)
			}
			cur = sl[0]
		}
		return cur
	}

	t.Run("truncation at MaxRecordDepth harvests nested secrets", func(t *testing.T) {
		t.Parallel()
		apiSec := "synth-depth-api-sec-1111"
		maskSec := "synth-depth-mask-sec-2222"
		deep := map[string]any{
			"api_key": apiSec,
			"nested":  map[string]any{"wrapped": testMasked{raw: maskSec}},
		}
		sink := make(map[string]struct{})
		got, err := sanitize.NormalizeValue(wrap(sanitize.MaxRecordDepth, deep), scrubber, false, sink, sanitize.MaxStringLen, unwrapTestMasked)
		if err != nil {
			t.Fatalf("NormalizeValue() unexpected error: %v", err)
		}
		if leaf := unwrapAt(sanitize.MaxRecordDepth, got); leaf != sanitize.TruncationMarker {
			t.Fatalf("NormalizeValue() leaf = %#v, want %q", leaf, sanitize.TruncationMarker)
		}
		for _, want := range []string{apiSec, maskSec} {
			if _, ok := sink[want]; !ok {
				t.Errorf("missing harvested secret %q at MaxRecordDepth, got %v", want, sink)
			}
		}
	})

	t.Run("slice overflow at MaxRecordDepth-1 harvests nested secrets", func(t *testing.T) {
		t.Parallel()
		firstVal := "synth-slice-ovf-one-3333"
		secondVal := "synth-slice-ovf-two-4444"
		items := make([]any, sanitize.MaxCollectionItems+2)
		for i := range sanitize.MaxCollectionItems {
			items[i] = i
		}
		items[sanitize.MaxCollectionItems] = map[string]any{"api_key": firstVal}
		items[sanitize.MaxCollectionItems+1] = map[string]any{"wrapped": testMasked{raw: secondVal}}
		sink := make(map[string]struct{})
		if _, err := sanitize.NormalizeValue(wrap(sanitize.MaxRecordDepth-1, items), scrubber, false, sink, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
			t.Fatalf("NormalizeValue(slice) unexpected error: %v", err)
		}
		for _, want := range []string{firstVal, secondVal} {
			if _, ok := sink[want]; !ok {
				t.Errorf("missing harvested slice overflow secret %q, got %v", want, sink)
			}
		}
	})

	t.Run("map overflow at MaxRecordDepth-1 harvests nested secrets", func(t *testing.T) {
		t.Parallel()
		firstVal := "synth-map-ovf-one-5555"
		secondVal := "synth-map-ovf-two-6666"
		m := make(map[string]any, sanitize.MaxCollectionItems+2)
		for i := range sanitize.MaxCollectionItems {
			m["a"+string(rune('a'+(i/26)))+string(rune('a'+(i%26)))] = i
		}
		m["zz1"] = map[string]any{"api_key": firstVal}
		m["zz2"] = map[string]any{"wrapped": testMasked{raw: secondVal}}
		sink := make(map[string]struct{})
		if _, err := sanitize.NormalizeValue(wrap(sanitize.MaxRecordDepth-1, m), scrubber, false, sink, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
			t.Fatalf("NormalizeValue(map) unexpected error: %v", err)
		}
		for _, want := range []string{firstVal, secondVal} {
			if _, ok := sink[want]; !ok {
				t.Errorf("missing harvested map overflow secret %q, got %v", want, sink)
			}
		}
	})

	t.Run("non-overflow sensitive map key at MaxRecordDepth-1 harvests nested secrets", func(t *testing.T) {
		t.Parallel()
		nestedVal := "synth-mask-key-7777"
		m := map[string]any{
			"auth": map[string]any{"password": nestedVal},
		}
		sink := make(map[string]struct{})
		got, err := sanitize.NormalizeValue(wrap(sanitize.MaxRecordDepth-1, m), scrubber, false, sink, sanitize.MaxStringLen, unwrapTestMasked)
		if err != nil {
			t.Fatalf("NormalizeValue(sensitive map) unexpected error: %v", err)
		}
		outMap, ok := unwrapAt(sanitize.MaxRecordDepth-1, got).(map[string]any)
		if !ok || outMap["auth"] != sanitize.RedactedPlaceholder {
			t.Fatalf("got %#v, want auth=%q", got, sanitize.RedactedPlaceholder)
		}
		if _, ok := sink[nestedVal]; !ok {
			t.Errorf("missing harvested nested secret %q at MaxRecordDepth-1, got %v", nestedVal, sink)
		}
	})

	t.Run("forceMask and Masked at MaxRecordDepth harvest nested secrets", func(t *testing.T) {
		t.Parallel()
		forcedVal := "synth-forced-depth-8888"
		maskedVal := "synth-masked-depth-9999"
		sink := make(map[string]struct{})
		if _, err := sanitize.NormalizeValue(map[string]any{"k": forcedVal}, scrubber, true, sink, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
			t.Fatalf("NormalizeValue(forceMask) error: %v", err)
		}
		if _, err := sanitize.NormalizeValue(testMasked{raw: map[string]any{"k": maskedVal}}, scrubber, false, sink, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
			t.Fatalf("NormalizeValue(Masked) error: %v", err)
		}
		for _, want := range []string{forcedVal, maskedVal} {
			if _, ok := sink[want]; !ok {
				t.Errorf("missing harvested secret %q at MaxRecordDepth, got %v", want, sink)
			}
		}
	})
}

func TestHarvestSecretsSensitiveStructFieldName(t *testing.T) {
	t.Parallel()

	secret := "synth-struct-field-sec-7777"
	payload := struct {
		APIKey string
		Label  string
	}{
		APIKey: secret,
		Label:  "ok",
	}
	sink := make(map[string]struct{})
	sanitize.HarvestSecrets(payload, sink, "", unwrapTestMasked)
	if _, ok := sink[secret]; !ok {
		t.Errorf("expected sensitive struct field APIKey secret %q to be harvested, got %v", secret, sink)
	}
}

func TestNormalizeValuePreservesFloat32Precision(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{})
	got, err := sanitize.NormalizeValue(float32(0.1), scrubber, false, nil, sanitize.MaxStringLen, unwrapTestMasked)
	if err != nil {
		t.Fatalf("NormalizeValue(float32(0.1)) unexpected error: %v", err)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal(%#v) error: %v", got, err)
	}
	if string(b) != "0.1" {
		t.Fatalf("marshaled float32(0.1) = %s (type %T), want 0.1", b, got)
	}
}

func TestMaskedDSNFullRedactionAndUnrelatedPreserved(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	dsn := "https://svc:" + "synth-dsn-pw-1111" + "@api.example.invalid/hook/synth-path-tok-2222?sig=synth-sig-3333"
	secrets := make(map[string]struct{})
	if _, err := sanitize.NormalizeValue(testMasked{raw: dsn}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
		t.Fatalf("NormalizeValue(masked dsn) error: %v", err)
	}

	got := sanitize.ScrubTextMultiline("called "+dsn, scrubber, secrets)
	if got != "called ***" {
		t.Errorf("ScrubTextMultiline(masked dsn) = %q, want %q", got, "called ***")
	}

	// Simulate an earlier record normalized with secrets=nil before the masked DSN was seen.
	earlyNorm, err := sanitize.NormalizeValue("earlier "+dsn, scrubber, false, nil, sanitize.MaxStringLen, unwrapTestMasked)
	if err != nil {
		t.Fatalf("NormalizeValue(early) error: %v", err)
	}
	scrubbedEarly := sanitize.ScrubJSONValue(earlyNorm, secrets, scrubber, sanitize.MaxStringLen)
	if scrubbedEarly != "earlier ***" {
		t.Errorf("ScrubJSONValue(early dsn) = %#v, want %q", scrubbedEarly, "earlier ***")
	}

	// Unrelated DSN keeps its host/path intact with only userinfo redacted.
	other := "https://other:" + "synth-other-pw-4444" + "@safe.example.invalid/ok"
	gotOther := sanitize.ScrubTextMultiline("other "+other, scrubber, secrets)
	if gotOther != "other https://***@safe.example.invalid/ok" {
		t.Errorf("ScrubTextMultiline(other dsn) = %q, want %q", gotOther, "other https://***@safe.example.invalid/ok")
	}

	// Secret matching a DSN delimiter must not prevent ScrubDSNCredentials from redacting unrelated DSNs.
	delimSecrets := map[string]struct{}{"@db.internal": {}, "postgres://": {}}
	unrelated := "connect postgres://admin:" + "synth-other-pw-9999" + "@db.internal:5432/app"
	gotDelim := sanitize.ScrubTextMultiline(unrelated, scrubber, delimSecrets)
	if strings.Contains(gotDelim, "synth-other-pw-9999") || strings.Contains(gotDelim, "admin:") {
		t.Errorf("ScrubTextMultiline(delimiter secret) leaked DSN credential: %q", gotDelim)
	}

	// Short-host masked DSN (after '@' shorter than 4 chars) still redacts fully.
	shortDSN := "https://user:" + "synth-short-pw" + "@db"
	shortSecrets := map[string]struct{}{shortDSN: {}}
	if gotShort := sanitize.ScrubTextMultiline("call "+shortDSN, scrubber, shortSecrets); gotShort != "call ***" {
		t.Errorf("ScrubTextMultiline(short-host masked dsn) = %q, want %q", gotShort, "call ***")
	}
}

func TestPathScrubberCaseInsensitive(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{
		HomeDir:         `C:\Users\Ada`,
		TempDirs:        []string{`C:\Users\Ada\AppData\Local\Temp`},
		CaseInsensitive: true,
	})
	cases := []struct {
		in   string
		want string
	}{
		{in: `open c:\users\ada\.config\app`, want: `open ~/.config\app`},
		{in: `tmp c:\USERS\ada\AppData\Local\Temp\x.txt`, want: `tmp <tmp>/x.txt`},
	}
	for _, tc := range cases {
		if got := scrubber.Scrub(tc.in); got != tc.want {
			t.Errorf("Scrub(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHarvestSeqSecretsByteSliceAndScalars(t *testing.T) {
	t.Parallel()

	dsnPw := "synth-bytes-dsn-pw-8841"
	lateSecret := "synth-after-bytes-9921"
	rawBytes := append([]byte("https://svc:"+dsnPw+"@db.internal "), make([]byte, 300)...)
	ints := make([]int, 300)
	secrets := make(map[string]struct{})
	sanitize.HarvestSecrets([]any{rawBytes, ints, testMasked{raw: lateSecret}}, secrets, "", unwrapTestMasked)

	if _, ok := secrets[lateSecret]; !ok {
		t.Fatalf("secret after 300-byte slice and 300-int slice was not harvested: %v", secrets)
	}
	if _, ok := secrets[dsnPw]; !ok {
		t.Fatalf("DSN password inside []byte was not harvested: %v", secrets)
	}
}

func TestMultilineSecretWithTabAndSpacesRedacted(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	line := "user\tsynth-tab-secret-1234  end"
	raw := "header\r" + line
	secrets := make(map[string]struct{})
	if _, err := sanitize.NormalizeValue(testMasked{raw: raw}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
		t.Fatalf("NormalizeValue error: %v", err)
	}
	got := sanitize.ScrubTextMultiline("auth failed: "+line, scrubber, secrets)
	if strings.Contains(got, "synth-tab-secret-1234") {
		t.Fatalf("multiline secret with tab/spaces and bare CR leaked: %q", got)
	}
}

func TestScrubJSONMapAndValueCaps(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	bigMap := make(map[string]any, 200)
	for i := range 200 {
		bigMap[string(rune('a'+(i%26)))+strings.Repeat("x", i%10)+string(rune('0'+(i/26)))] = i
	}
	gotMap := sanitize.ScrubJSONMap(bigMap, nil, scrubber, sanitize.MaxStringLen)
	if len(gotMap) != sanitize.MaxCollectionItems+1 || gotMap["_truncated"] != sanitize.TruncationMarker {
		t.Fatalf("ScrubJSONMap cap unexpected: len=%d trunc=%v", len(gotMap), gotMap["_truncated"])
	}

	// Valid live-captured 32-key + _truncated map stays intact.
	liveMap := make(map[string]any, sanitize.MaxCollectionItems+1)
	for i := range sanitize.MaxCollectionItems {
		liveMap[strings.Repeat("k", 1)+string(rune('A'+i))] = i
	}
	liveMap["_truncated"] = sanitize.TruncationMarker
	gotLiveMap := sanitize.ScrubJSONMap(liveMap, nil, scrubber, sanitize.MaxStringLen)
	if len(gotLiveMap) != sanitize.MaxCollectionItems+1 || gotLiveMap["_truncated"] != sanitize.TruncationMarker {
		t.Fatalf("live 32+_truncated map altered: len=%d trunc=%v", len(gotLiveMap), gotLiveMap["_truncated"])
	}

	bigSlice := make([]any, 50)
	for i := range bigSlice {
		bigSlice[i] = i
	}
	gotSlice, ok := sanitize.ScrubJSONValue(bigSlice, nil, scrubber, sanitize.MaxStringLen).([]any)
	if !ok || len(gotSlice) != sanitize.MaxCollectionItems+1 || gotSlice[sanitize.MaxCollectionItems] != sanitize.TruncationMarker {
		t.Fatalf("ScrubJSONValue slice cap unexpected: ok=%v len=%d", ok, len(gotSlice))
	}

	nested := any("leaf")
	for range sanitize.MaxRecordDepth + 3 {
		nested = []any{nested}
	}
	cur := sanitize.ScrubJSONValue(nested, nil, scrubber, sanitize.MaxStringLen)
	for range sanitize.MaxRecordDepth {
		sl, ok := cur.([]any)
		if !ok || len(sl) != 1 {
			t.Fatalf("unexpected nesting before cap: %#v", cur)
		}
		cur = sl[0]
	}
	if cur != sanitize.TruncationMarker {
		t.Fatalf("expected depth cap marker %q, got %#v", sanitize.TruncationMarker, cur)
	}
}

func FuzzScrubSecretsAndUnsafeUnicode(f *testing.F) {
	f.Add("synthSecret1234", "prefix ", " suffix", "hello\x1b[31m\u202eworld\nline2", true, 16)
	f.Add("abcdefghijkl", "", "", "café €10 → OK", false, 5)
	f.Fuzz(func(t *testing.T, secret, prefix, suffix, anyText string, multiline bool, maxBytes int) {
		if len(secret) >= sanitize.MinTransientSecretLen {
			raw := prefix + secret + suffix
			secrets := map[string]struct{}{secret: {}}
			once := sanitize.ScrubSecrets(raw, secrets)
			twice := sanitize.ScrubSecrets(once, secrets)
			if strings.Contains(once, secret) {
				t.Fatalf("secret leaked in %q", once)
			}
			if once != twice {
				t.Fatalf("ScrubSecrets not idempotent: %q != %q", once, twice)
			}
		}

		clean := sanitize.StripUnsafeUnicode(anyText, multiline)
		check := clean
		if multiline {
			check = strings.ReplaceAll(check, "\n", "")
		}
		if sanitize.HasUnsafeUnicode(check) {
			t.Fatalf("StripUnsafeUnicode(multiline=%v) left unsafe rune in %q", multiline, clean)
		}
		if sanitize.StripUnsafeUnicode(clean, multiline) != clean {
			t.Fatalf("StripUnsafeUnicode not idempotent on %q", clean)
		}

		bound := max(0, min(maxBytes, 128))
		clipped := sanitize.ClipUTF8(anyText, bound)
		if len(clipped) > bound {
			t.Fatalf("ClipUTF8(%d) too long: len=%d", bound, len(clipped))
		}
		if utf8.ValidString(anyText) && !utf8.ValidString(clipped) {
			t.Fatalf("ClipUTF8(%d) produced invalid UTF-8 from valid input: %q", bound, clipped)
		}
	})
}

func FuzzCleanRepoRelativePath(f *testing.F) {
	f.Add("claim_auth_test.go")
	f.Add("../escape/file.go")
	f.Add(`dir\file.go`)
	f.Add("/etc/passwd")
	f.Add("javascript:alert(1)")
	f.Fuzz(func(t *testing.T, raw string) {
		clean, err := sanitize.CleanRepoRelativePath(raw)
		if err != nil {
			return
		}
		if clean == "" || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
			t.Fatalf("CleanRepoRelativePath(%q) returned escaping path %q", raw, clean)
		}
		if strings.Contains(clean, `\`) {
			t.Fatalf("CleanRepoRelativePath(%q) retained backslash: %q", raw, clean)
		}
	})
}

type testTextSecret string

func (t testTextSecret) MarshalText() ([]byte, error) {
	return []byte(t), nil
}

func TestScrubbingWriterBoundaries(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{
		RepoRoot: "/work/repo",
		TempDirs: []string{"/tmp/TestWriter123/001"},
	})
	sec := "synth-writer-secret-4815162342"
	secrets := map[string]struct{}{sec: {}}
	var out bytes.Buffer
	w := sanitize.NewScrubbingWriter(&out, scrubber, func() map[string]struct{} { return secrets })

	if _, err := io.WriteString(w, "sec "+sec[:10]); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, sec[10:]+"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "dsn https://u:synth-pw-77"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "@db.example.invalid/app\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, strings.Repeat("x", 8200)+" https://u:"+strings.Repeat("a", 320)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "@mid.example.invalid/app\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "next https://u:"+strings.Repeat("b", 9000)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "@long.example.invalid/done\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "tail /tmp/TestWriter123"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "/001/out.txt"); err != nil {
		t.Fatal(err)
	}
	w.Flush()

	got := out.String()
	for _, leak := range []string{sec, sec[:10], "synth-pw-77", strings.Repeat("a", 20), strings.Repeat("b", 20), "/tmp/TestWriter123"} {
		if strings.Contains(got, leak) {
			t.Fatalf("ScrubbingWriter leaked %q", leak)
		}
	}
	for _, want := range []string{"sec ***", "dsn https://***@db.example.invalid/app", "https://***@mid.example.invalid/app", "https://***@long.example.invalid/done", "tail <tmp>/out.txt"} {
		if !strings.Contains(got, want) {
			t.Fatalf("ScrubbingWriter missing %q", want)
		}
	}
}

func TestSanitizeHeadingAndDocstringCollapsiblePrefixDSN(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})
	dsnPw := "synth-prefix-dsn-991122"
	dsn := "postgres://admin:" + dsnPw + "@db.example.invalid/prod"

	heading := strings.Repeat(" ", 4100) + dsn
	if got := sanitize.SanitizeHeadingText(heading, scrubber, sanitize.MaxStringLen); strings.Contains(got, dsnPw) || !strings.Contains(got, "postgres://***@db.example.invalid/prod") {
		t.Fatalf("SanitizeHeadingText leaked or lost DSN: %q", got)
	}

	commentPrefix := "<!-- " + strings.Repeat("x", sanitize.MaxSummaryLen*5) + " -->"
	doc := commentPrefix + dsn
	if got := sanitize.SanitizeDocstring(doc, scrubber); strings.Contains(got, dsnPw) || !strings.Contains(got, "postgres://***@db.example.invalid/prod") {
		t.Fatalf("SanitizeDocstring leaked or lost DSN: %q", got)
	}

	splitCommentDSN := "postgres://" + "user:pw<!-- comment -->@db.example.invalid/prod"
	if got := sanitize.SanitizeDocstring(splitCommentDSN, scrubber); strings.Contains(got, "user:pw") || got != "postgres://***@db.example.invalid/prod" {
		t.Fatalf("SanitizeDocstring comment-split DSN leaked: %q", got)
	}
}

func TestHarvestMaskedErrorAndTextMarshaler(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{})
	errSecret := "synth-err-secret-441122"
	wrappedErr := fmt.Errorf("connect failed: %w", errors.New(errSecret))
	textSecret := testTextSecret("synth-text-secret-556677")
	dsnErr := errors.New("dial postgres://" + "app:" + "synth-err-dsn-7788@db.example.invalid/app")
	maskedDSNErr := errors.New("dial postgres://" + "app:" + "synth-masked-err-dsn-8899@db.example.invalid/app")

	secrets := make(map[string]struct{})
	if _, err := sanitize.NormalizeValue(testMasked{raw: wrappedErr}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
		t.Fatalf("NormalizeValue(masked error) error: %v", err)
	}
	if _, err := sanitize.NormalizeValue(testMasked{raw: textSecret}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
		t.Fatalf("NormalizeValue(masked TextMarshaler) error: %v", err)
	}
	if _, err := sanitize.NormalizeValue(testMasked{raw: maskedDSNErr}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
		t.Fatalf("NormalizeValue(masked DSN error) error: %v", err)
	}
	sanitize.HarvestSecrets(dsnErr, secrets, "", unwrapTestMasked)

	for _, want := range []string{errSecret, string(textSecret), "synth-err-dsn-7788", "synth-masked-err-dsn-8899"} {
		if scrubbed := sanitize.ScrubSecrets("leak "+want, secrets); strings.Contains(scrubbed, want) {
			t.Fatalf("secret %q was not harvested: %q", want, scrubbed)
		}
	}
}

func TestSanitizeTagsCap(t *testing.T) {
	t.Parallel()

	raw := make([]string, sanitize.MaxTagsPerEvent+20)
	for i := range raw {
		raw[i] = fmt.Sprintf("tag-%03d", i)
	}
	got := sanitize.SanitizeTags(raw, sanitize.NewPathScrubber(sanitize.PathConfig{}), 64, nil)
	if len(got) != sanitize.MaxTagsPerEvent {
		t.Fatalf("len(SanitizeTags) = %d, want %d", len(got), sanitize.MaxTagsPerEvent)
	}
	if got[0] != "tag-000" || got[len(got)-1] != fmt.Sprintf("tag-%03d", sanitize.MaxTagsPerEvent-1) {
		t.Fatalf("unexpected tag slice bounds: first=%q last=%q", got[0], got[len(got)-1])
	}
}

func TestDSNSingleQuoteAndTokenOnlyURLRedaction(t *testing.T) {
	t.Parallel()

	dsnQuote := "postgres://app:s3cr'et-42@db.example.invalid:5432/prod"
	if got := sanitize.ScrubDSNCredentials(dsnQuote); got != "postgres://***@db.example.invalid:5432/prod" {
		t.Fatalf("ScrubDSNCredentials(single-quote) = %q", got)
	}

	var out bytes.Buffer
	w := sanitize.NewScrubbingWriter(&out, sanitize.NewPathScrubber(sanitize.PathConfig{}), nil)
	if _, err := io.WriteString(w, "conn postgres://app:"+strings.Repeat("a", 8500)+"'tail@db.example.invalid/prod\n"); err != nil {
		t.Fatal(err)
	}
	w.Flush()
	if strings.Contains(out.String(), "'tail") || !strings.Contains(out.String(), "postgres://***@db.example.invalid/prod") {
		t.Fatalf("ScrubbingWriter leaked single-quote long DSN: %q", out.String())
	}

	secrets := make(map[string]struct{})
	sanitize.HarvestSecrets("https://tok%2Fsecret-99@api.example.invalid/v1", secrets, "", unwrapTestMasked)
	if got := sanitize.ScrubSecrets("raw tok/secret-99 leaked", secrets); strings.Contains(got, "tok/secret-99") {
		t.Fatalf("token-only percent-encoded DSN secret not harvested: %q", got)
	}

	u, err := url.Parse("https://tok%2Furl-88@api.example.invalid/v1")
	if err != nil {
		t.Fatal(err)
	}
	urlSecrets := make(map[string]struct{})
	sanitize.RecordSecret(u, urlSecrets, unwrapTestMasked)
	if got := sanitize.ScrubSecrets("raw tok/url-88 leaked", urlSecrets); strings.Contains(got, "tok/url-88") {
		t.Fatalf("*url.URL token-only username not harvested: %q", got)
	}

	emptyPwSecrets := make(map[string]struct{})
	sanitize.HarvestSecrets("https://tok%2Fempty-77:@api.example.invalid/v1", emptyPwSecrets, "", unwrapTestMasked)
	if got := sanitize.ScrubSecrets("raw tok/empty-77 leaked", emptyPwSecrets); strings.Contains(got, "tok/empty-77") {
		t.Fatalf("empty-password Basic Auth DSN username not harvested: %q", got)
	}
	uEmptyPw, err := url.Parse("https://tok%2Furlempty-66:@api.example.invalid/v1")
	if err != nil {
		t.Fatal(err)
	}
	urlEmptyPwSecrets := make(map[string]struct{})
	sanitize.RecordSecret(uEmptyPw, urlEmptyPwSecrets, unwrapTestMasked)
	if got := sanitize.ScrubSecrets("raw tok/urlempty-66 leaked", urlEmptyPwSecrets); strings.Contains(got, "tok/urlempty-66") {
		t.Fatalf("*url.URL empty-password Basic Auth username not harvested: %q", got)
	}
}

func TestValidSlugReRejectsHyphenEdgesAndDoubleHyphens(t *testing.T) {
	t.Parallel()

	for _, good := range []string{"a", "auth", "auth-v2", "a-b-c", "123"} {
		if !sanitize.ValidSlugRe.MatchString(good) {
			t.Errorf("ValidSlugRe rejected valid slug %q", good)
		}
	}
	for _, bad := range []string{"", "-", "---", "-auth", "auth-", "a--b", "Auth"} {
		if sanitize.ValidSlugRe.MatchString(bad) {
			t.Errorf("ValidSlugRe accepted invalid slug %q", bad)
		}
	}
}

func TestNormalizeMapSecretBudgetIsolationAndCompositeCap(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{})
	big := make([]string, 300)
	for i := range big {
		big[i] = fmt.Sprintf("item-%03d", i)
	}
	lateSec := "synth-late-map-secret-88412"
	secrets := make(map[string]struct{})
	_, err := sanitize.NormalizeValue(map[string]any{
		"a_secret": big,
		"z_token":  testMasked{raw: lateSec},
	}, scrubber, false, secrets, sanitize.MaxStringLen, unwrapTestMasked)
	if err == nil || !strings.Contains(err.Error(), "secret-harvesting") {
		t.Fatalf("expected fail-closed secret-harvesting truncation error on 300-item secret slice, got: %v", err)
	}
	if got := sanitize.ScrubSecrets("leak "+lateSec, secrets); strings.Contains(got, lateSec) {
		t.Fatalf("later sensitive map entry starved by earlier large entry: %q", got)
	}

	// Deep composite slice stays bounded by total node budget in ScrubJSONValue.
	leaf := make([]any, 32)
	for i := range leaf {
		leaf[i] = strings.Repeat("x", 100)
	}
	mid := make([]any, 32)
	for i := range mid {
		mid[i] = leaf
	}
	scrubbed := sanitize.ScrubJSONValue(mid, nil, scrubber, sanitize.MaxStringLen)
	b, err := json.Marshal(scrubbed)
	if err != nil {
		t.Fatalf("json.Marshal(scrubbed) error: %v", err)
	}
	if !strings.Contains(string(b), sanitize.TruncationMarker) {
		t.Fatalf("expected composite node cap truncation marker in scrubbed output")
	}
	if len(b) > 100_000 {
		t.Fatalf("scrubbed composite value too large: %d bytes", len(b))
	}
}

func TestHarvestSecretsExtractsUnmaskedURLCredentials(t *testing.T) {
	t.Parallel()

	ptrPass := "synth-url-ptr-pw-4411"
	valPass := "synth-url-val-pw-5522"
	relPass := "synth-url-rel-pw-6633"
	ptrURL, err := url.Parse("postgres://svc:" + ptrPass + "@db.example.invalid/prod")
	if err != nil {
		t.Fatal(err)
	}
	valURL, err := url.Parse("redis://cache:" + valPass + "@cache.example.invalid/0")
	if err != nil {
		t.Fatal(err)
	}
	relURL, err := url.Parse("//svc:" + relPass + "@rel.example.invalid/prod")
	if err != nil {
		t.Fatal(err)
	}

	secrets := make(map[string]struct{})
	sanitize.HarvestSecrets([]any{ptrURL, *valURL, relURL}, secrets, "", unwrapTestMasked)

	for _, want := range []string{ptrPass, valPass, relPass} {
		if got := sanitize.ScrubSecrets("failed with "+want, secrets); strings.Contains(got, want) {
			t.Fatalf("HarvestSecrets missed unmasked url.URL credential %q: %q", want, got)
		}
	}
	if got := sanitize.ScrubSecrets("host db.example.invalid/prod", secrets); got != "host db.example.invalid/prod" {
		t.Fatalf("HarvestSecrets over-redacted non-secret URL host/path: %q", got)
	}
}

func TestDiagramSlugMermaidAndFilenameHelpers(t *testing.T) {
	t.Parallel()

	if got := sanitize.Slugify("  Order_Flow / v2!! "); got != "order-flow-v2" {
		t.Errorf("Slugify() = %q, want order-flow-v2", got)
	}
	if got := sanitize.TitleFromSlug("sdk-http-api"); got != "SDK HTTP API" {
		t.Errorf("TitleFromSlug() = %q, want SDK HTTP API", got)
	}
	if got := sanitize.TitleFromSlug(""); got != "Diagrams" {
		t.Errorf("TitleFromSlug(\"\") = %q, want Diagrams", got)
	}

	if got, err := sanitize.SanitizeDiagramGroup("", "orders"); err != nil || got != "orders" {
		t.Errorf("SanitizeDiagramGroup fallback = (%q, %v), want (orders, nil)", got, err)
	}
	if _, err := sanitize.SanitizeDiagramGroup("readme", "orders"); err == nil {
		t.Error("expected reserved diagram group slug error")
	}
	if _, err := sanitize.SanitizeDiagramGroup(strings.Repeat("a", sanitize.MaxDiagramGroupLen+1), "orders"); err == nil {
		t.Error("expected overlong diagram group slug error")
	}
	if _, err := sanitize.SanitizeDiagramGroup("!!!", ""); err == nil {
		t.Error("expected invalid diagram group slug error")
	}

	for _, tc := range []struct {
		in   string
		want string
	}{
		{in: "internal/cli", want: "internal_cli"},
		{in: "123pkg", want: "n_123pkg"},
		{in: "subgraph", want: "subgraph_node"},
		{in: "loop", want: "loop_node"},
		{in: "actor", want: "actor_node"},
		{in: "!!!", want: "n_item"},
	} {
		if got := sanitize.MermaidID(tc.in); got != tc.want {
			t.Errorf("MermaidID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	secrets := map[string]struct{}{"synth-mmd-sec-42": {}}
	raw := `Hello "x" & %#%{init:{'maxTextSize':1}}%#% {break} <!-- hide --> synth-mmd-sec-42 <script>;`
	gotLabel := sanitize.MermaidLabel(raw, nil, 200, secrets)
	for _, forbidden := range []string{"%%", "{", "}", "<!--", "hide", "synth-mmd-sec-42", "<script>", `"`, ";", "#"} {
		if strings.Contains(gotLabel, forbidden) {
			t.Errorf("MermaidLabel leaked %q in %q", forbidden, gotLabel)
		}
	}

	if got := sanitize.MermaidEdgeLabel("GET /items/{id}", nil, 64, nil); got != "GET /items/{id}" {
		t.Errorf("MermaidEdgeLabel route template = %q, want %q", got, "GET /items/{id}")
	}
	if got := sanitize.MermaidEdgeLabel("POST /x; %%{init:{}}%%", nil, 64, nil); strings.Contains(got, "%%") || strings.Contains(got, ";") {
		t.Errorf("MermaidEdgeLabel leaked directive or semicolon: %q", got)
	}

	if !sanitize.IsClaimTestFilename("pkg/claim_auth_test.go") {
		t.Error("expected IsClaimTestFilename true for claim_auth_test.go")
	}
	for _, bad := range []string{"auth_test.go", "claim_test.go", "claim___test.go"} {
		if sanitize.IsClaimTestFilename(bad) {
			t.Errorf("expected IsClaimTestFilename false for %q", bad)
		}
	}
	if got := sanitize.FormatValueDisplay(map[string]any{"b": 2, "a": 1}); got != `{"a":1,"b":2}` {
		t.Errorf("FormatValueDisplay(map) = %q", got)
	}
}

func TestSafeIdentifierExemptionAndMermaidEdgeHelpers(t *testing.T) {
	t.Parallel()

	// Narrow value-gated identifier exemption: safe identifier names stay readable.
	for _, tc := range []struct {
		key  string
		val  any
		want bool
	}{
		{key: "cookie_name", val: "session_id", want: false},
		{key: "auth_header_name", val: "X-API-Key", want: false},
		{key: "token_env_name", val: "API_TOKEN", want: false},
		{key: "secret_env_var", val: "APP_SECRET", want: false},
		// Non-identifier values or broader header/env/cookie keys MUST remain masked.
		{key: "cookie_name", val: "sid=super-secret-value", want: true},
		{key: "cookie_name", val: "Bearer abc", want: true},
		{key: "cookie_name", val: strings.Repeat("a", 65), want: true},
		{key: "cookie_name", val: testMasked{raw: "session_id"}, want: true},
		{key: "auth_header", val: "X-API-Key", want: true},
		{key: "cookie_header", val: "session_id", want: true},
		{key: "secret_env", val: "APP_SECRET", want: true},
		{key: "api_key_name", val: "MY_KEY", want: true},
	} {
		if got := sanitize.ShouldMaskEntry(tc.key, tc.val, unwrapTestMasked); got != tc.want {
			t.Errorf("ShouldMaskEntry(%q, %#v) = %v, want %v", tc.key, tc.val, got, tc.want)
		}
	}

	// Newly reserved Mermaid IDs must be suffixed with _node.
	for _, kw := range []string{"as", "call", "default", "href", "left", "o", "of", "over", "right", "x"} {
		if got := sanitize.MermaidID(kw); got != kw+"_node" {
			t.Errorf("MermaidID(%q) = %q, want %q", kw, got, kw+"_node")
		}
	}

	// MermaidEdgeLabel strips pipes, backslashes, and comments, and scrubs DSN credentials and paths before replacing colons.
	edge := sanitize.MermaidEdgeLabel(`CLI | run \ path <!-- x -->`, nil, 40, nil)
	for _, bad := range []string{"|", `\`, "<!--", "x"} {
		if strings.Contains(edge, bad) {
			t.Errorf("MermaidEdgeLabel leaked %q in %q", bad, edge)
		}
	}
	winScrubber := sanitize.NewPathScrubber(sanitize.PathConfig{
		HomeDir:         `C:\Users\Ada`,
		CaseInsensitive: true,
	})
	dsnEdge := sanitize.MermaidEdgeLabel("call https://"+"svc:"+"synth-edge-dsn-9911"+"@api.example.invalid/v1 from "+`C:\Users\Ada\repo`, winScrubber, 120, nil)
	for _, leaked := range []string{"synth-edge-dsn-9911", `C:\Users\Ada`, `Users\Ada`, ":"} {
		if strings.Contains(dsnEdge, leaked) {
			t.Errorf("MermaidEdgeLabel leaked %q in %q", leaked, dsnEdge)
		}
	}
	if !strings.Contains(dsnEdge, "***@api.example.invalid") || !strings.Contains(dsnEdge, "~") {
		t.Errorf("MermaidEdgeLabel did not preserve scrubbed DSN/home placeholders: %q", dsnEdge)
	}
	trunc := sanitize.TruncateMermaidText(strings.Repeat("a", 50), 12)
	if len(trunc) > 12 || !strings.HasSuffix(trunc, "...") || strings.ContainsAny(trunc, "[]") {
		t.Errorf("TruncateMermaidText = %q, want <= 12 bytes ending with ... and no brackets", trunc)
	}

	// HarvestSecrets traverses wrapped errors (fmt.Errorf("%w") / errors.Join) without over-redacting plain errors.
	secretVal := "demo-wrapped-val"
	fieldSecretVal := "demo-field-val"
	wrapped := fmt.Errorf("outer context: %w", &wrappedMaskedError{Inner: testMasked{raw: secretVal}})
	plainStructWrapped := fmt.Errorf("db fail: %w", &secretFieldError{SecretToken: fieldSecretVal, Msg: "denied"})
	harvested := make(map[string]struct{})
	sanitize.HarvestSecrets(wrapped, harvested, "", unwrapTestMasked)
	sanitize.HarvestSecrets(plainStructWrapped, harvested, "", unwrapTestMasked)
	if _, ok := harvested[secretVal]; !ok {
		t.Errorf("HarvestSecrets missed MaskedValue inside wrapped error: %v", harvested)
	}
	if _, ok := harvested[fieldSecretVal]; !ok {
		t.Errorf("HarvestSecrets missed sensitive struct field inside wrapped error: %v", harvested)
	}
}

type wrappedMaskedError struct{ Inner any }

func (w *wrappedMaskedError) Error() string { return "wrapped" }

type secretFieldError struct {
	SecretToken string
	Msg         string
}

func (e *secretFieldError) Error() string { return e.Msg + ": " + e.SecretToken }

type unexportedCredError struct {
	apiKey     string
	tokenBytes []byte
	rawSecret  [12]byte
	nested     *unexportedInnerCred
	msg        string
}

type unexportedInnerCred struct {
	password string
}

func (e *unexportedCredError) Error() string { return e.msg + ": " + e.apiKey }

func TestHarvestAndRecordUnexportedStructCredentialFields(t *testing.T) {
	t.Parallel()

	var raw [12]byte
	copy(raw[:], "demo-raw-val")
	innerVal := "demo-inner-val"
	errVal := fmt.Errorf("request failed: %w", &unexportedCredError{
		apiKey:     "demo-unexp-key-val",
		tokenBytes: []byte("demo-unexp-bytes-val"),
		rawSecret:  raw,
		nested:     &unexportedInnerCred{password: innerVal},
		msg:        "denied",
	})
	harvested := make(map[string]struct{})
	sanitize.HarvestSecrets(errVal, harvested, "", unwrapTestMasked)
	for _, want := range []string{
		"demo-unexp-key-val",
		"demo-unexp-bytes-val",
		"demo-raw-val",
		"demo-inner-val",
	} {
		if _, ok := harvested[want]; !ok {
			t.Errorf("HarvestSecrets missed unexported credential %q: %v", want, harvested)
		}
	}
	if _, ok := harvested["denied"]; ok {
		t.Errorf("HarvestSecrets over-harvested non-sensitive unexported msg field: %v", harvested)
	}

	recorded := make(map[string]struct{})
	if truncated := sanitize.RecordSecret(errVal, recorded, unwrapTestMasked); truncated {
		t.Fatal("RecordSecret unexpectedly truncated small unexported error struct")
	}
	for _, want := range []string{
		"demo-unexp-key-val",
		"demo-unexp-bytes-val",
		"demo-raw-val",
		"demo-inner-val",
	} {
		if _, ok := recorded[want]; !ok {
			t.Errorf("RecordSecret missed unexported credential %q: %v", want, recorded)
		}
	}
}

type unexportedMaskedBox struct {
	v any
	u *url.URL
}

type demoMasked struct {
	secret any
}

func TestRound2SecretHardeningUnexportedMaskedURLTailAndClippedKey(t *testing.T) {
	t.Parallel()

	// 1. Unexported MaskedValue-like struct and unexported *url.URL are harvested without CanInterface.
	u := &url.URL{Scheme: "https", User: url.UserPassword("svc", "demo-pw@99:val"), Host: "api.example.invalid", Path: "/v1"}
	uTok := &url.URL{Scheme: "https", User: url.User("demo-url-tok-val"), Host: "api.example.invalid", Path: "/v2"}
	box := unexportedMaskedBox{
		v: demoMasked{secret: "demo-unexp-masked-val"},
		u: u,
	}
	boxTok := unexportedMaskedBox{u: uTok}
	harvested := make(map[string]struct{})
	sanitize.HarvestSecrets(box, harvested, "", unwrapTestMasked)
	sanitize.HarvestSecrets(boxTok, harvested, "", unwrapTestMasked)
	for _, want := range []string{"demo-unexp-masked-val", "demo-pw@99:val", "demo-pw%4099%3Aval", "demo-url-tok-val"} {
		if _, ok := harvested[want]; !ok {
			t.Errorf("HarvestSecrets missed unexported field secret %q: %v", want, harvested)
		}
	}

	// 2. 270 non-secret keys sorted before "z_token" must not starve tail harvesting, and oversized tail secrets fail closed.
	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{})
	wideMap := make(map[string]any, 275)
	for i := range 270 {
		wideMap[fmt.Sprintf("a_%03d", i)] = fmt.Sprintf("plain-%d", i)
	}
	wideMap["z_token"] = "demo-tail-secret-val"
	tailSecrets := make(map[string]struct{})
	if _, err := sanitize.NormalizeValue(wideMap, scrubber, false, tailSecrets, sanitize.MaxStringLen, unwrapTestMasked); err != nil {
		t.Fatalf("NormalizeValue(wideMap) unexpected error: %v", err)
	}
	if _, ok := tailSecrets["demo-tail-secret-val"]; !ok {
		t.Fatalf("tail secret was starved by 270 preceding non-secret keys: %v", tailSecrets)
	}

	wideMap["zz_secret"] = make([]string, 300)
	if _, err := sanitize.NormalizeValue(wideMap, scrubber, false, make(map[string]struct{}), sanitize.MaxStringLen, unwrapTestMasked); err == nil {
		t.Fatal("expected oversized secret in map tail (>32) to fail closed")
	}

	// 3. Key clipped past MaxKeyLen that loses non-secret suffix ("_count") must still mask its value.
	clippedKey := "token_" + strings.Repeat("a", 130) + "_count"
	norm, err := sanitize.NormalizeValue(map[string]any{clippedKey: "demo-clipped-val"}, scrubber, false, make(map[string]struct{}), sanitize.MaxStringLen, unwrapTestMasked)
	if err != nil {
		t.Fatalf("NormalizeValue(clippedKey) error: %v", err)
	}
	normMap, _ := norm.(map[string]any)
	for _, v := range normMap {
		if v != sanitize.RedactedPlaceholder {
			t.Fatalf("expected clipped sensitive key value masked, got %#v", normMap)
		}
	}

	// 4. Unexported and exported *url.URL struct fields harvest query secrets even with malformed sibling params and percent-encoding.
	type webhookErr struct {
		endpoint  *url.URL
		secretURL *url.URL
	}
	qTok := "synth-unexp-query-secret-9988"
	encTok := "synth-enc%2Ftoken%2B77"
	parsedHook, err := url.Parse("https://api.example.invalid/hook?bad=%ZZ&api_key=" + qTok)
	if err != nil {
		t.Fatal(err)
	}
	parsedEndpoint, err := url.Parse("https://api.example.invalid/v1?a=1;token=" + encTok)
	if err != nil {
		t.Fatal(err)
	}
	urlSecrets := make(map[string]struct{})
	sanitize.HarvestSecrets(webhookErr{endpoint: parsedEndpoint, secretURL: parsedHook}, urlSecrets, "", unwrapTestMasked)
	if got := sanitize.ScrubSecrets("failed "+parsedHook.String()+" "+parsedEndpoint.String(), urlSecrets); strings.Contains(got, qTok) || strings.Contains(got, encTok) || strings.Contains(got, "synth-enc/token+77") {
		t.Fatalf("URL query secret leaked: %q (secrets=%v)", got, urlSecrets)
	}

	// 5. Composite slice tail past MaxCollectionItems exhausting node budget fails closed on maps and nested string slices.
	tailOverflow := make([]any, sanitize.MaxCollectionItems+140)
	for i := range len(tailOverflow) - 1 {
		tailOverflow[i] = map[string]any{"a": 1, "b": 2}
	}
	tailOverflow[len(tailOverflow)-1] = map[string]any{"api_key": "synth-tail-overflow-sec-5511"}
	if _, err := sanitize.NormalizeValue(tailOverflow, scrubber, false, make(map[string]struct{}), sanitize.MaxStringLen, unwrapTestMasked); err == nil {
		t.Fatal("expected composite slice tail budget exhaustion to fail closed")
	}

	nestedStrTail := make([]any, sanitize.MaxCollectionItems+260)
	for i := range len(nestedStrTail) - 1 {
		nestedStrTail[i] = []any{}
	}
	dsnTailSec := "synth-dsn-tail-sec-4422"
	nestedStrTail[len(nestedStrTail)-1] = []string{"postgres://svc:" + dsnTailSec + "@db.invalid/app"}
	if _, err := sanitize.NormalizeValue(nestedStrTail, scrubber, false, make(map[string]struct{}), sanitize.MaxStringLen, unwrapTestMasked); err == nil {
		t.Fatal("expected tail budget exhaustion before nested []string DSN to fail closed")
	}

	// 6. Plain URL strings and *url.Error scrub and harvest sensitive query parameters without userinfo@.
	qStrSec := "synth-url-err-qtok-6123"
	uerr := &url.Error{Op: "Get", URL: "https://api.example.invalid/v1/items?api_key=" + qStrSec + "&page=2", Err: errors.New("timeout")}
	scrubbedURL := sanitize.ScrubDSNCredentials(uerr.Error())
	if strings.Contains(scrubbedURL, qStrSec) || !strings.Contains(scrubbedURL, "api_key=***&page=2") {
		t.Fatalf("ScrubDSNCredentials failed to scrub query token: %q", scrubbedURL)
	}
	errSecrets := make(map[string]struct{})
	sanitize.HarvestSecrets(uerr, errSecrets, "", unwrapTestMasked)
	if got := sanitize.ScrubSecrets("leaked "+qStrSec, errSecrets); strings.Contains(got, qStrSec) {
		t.Fatalf("HarvestSecrets(*url.Error) missed query token: %q (secrets=%v)", got, errSecrets)
	}

	// 7. context.Context and *testing.T fields are skipped by secretWalker instead of reflecting into internals.
	type ctxCarrier struct {
		ctx context.Context //nolint:containedctx // regression test verifying secretWalker skips context.Context fields
		tb  testing.TB
		key string
	}
	ctxSec := "synth-ctx-sibling-9901"
	ctxSecrets := make(map[string]struct{})
	if trunc := sanitize.RecordSecret(ctxCarrier{ctx: t.Context(), tb: t, key: ctxSec}, ctxSecrets, unwrapTestMasked); trunc {
		t.Fatal("RecordSecret(ctxCarrier) unexpectedly hit traversal budget")
	}
	if _, ok := ctxSecrets[ctxSec]; !ok {
		t.Fatalf("RecordSecret(ctxCarrier) missed sibling secret %q", ctxSec)
	}
}

func TestSecretURLQueryVariantAndFragmentAndWriterOverflow(t *testing.T) {
	t.Parallel()

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo"})

	// 1. Registered secret webhook URL with sensitive query param scrubs the full URL (including secret path/host).
	webhookURL := "https://hooks.example.invalid/secret-webhook-id-9911?token=synth-wh-tok-7722"
	secrets := make(map[string]struct{})
	sanitize.RecordSecret(webhookURL, secrets, unwrapTestMasked)
	if got := sanitize.ScrubTextMultiline("called "+webhookURL+" ok", scrubber, secrets); got != "called *** ok" {
		t.Fatalf("secret webhook URL leaked host/path: got %q, want %q", got, "called *** ok")
	}

	// 2. OAuth #fragment tokens scrub and harvest cleanly while leaving plain anchors intact.
	fragVal := "synth-oauth-frag-tok-8833"
	fragURL := "https://app.example.invalid/cb#access_token=" + fragVal + "&token_type=bearer"
	scrubbedFrag := sanitize.ScrubDSNCredentials(fragURL)
	if strings.Contains(scrubbedFrag, fragVal) || !strings.Contains(scrubbedFrag, "access_token=***") || !strings.Contains(scrubbedFrag, "token_type=bearer") {
		t.Fatalf("ScrubDSNCredentials missed OAuth fragment token: %q", scrubbedFrag)
	}
	if got := sanitize.ScrubDSNCredentials("https://example.invalid/docs#section-1"); got != "https://example.invalid/docs#section-1" {
		t.Fatalf("ScrubDSNCredentials altered plain anchor: %q", got)
	}
	fragSecrets := make(map[string]struct{})
	sanitize.HarvestSecrets(fragURL, fragSecrets, "", unwrapTestMasked)
	if got := sanitize.ScrubSecrets("leaked "+fragVal, fragSecrets); strings.Contains(got, fragVal) {
		t.Fatalf("HarvestSecrets missed OAuth fragment token: %q", got)
	}

	// 3. ScrubbingWriter scrubs query and fragment tokens across > 8 KiB single-line overflow cuts.
	t.Run("long path before query", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		w := sanitize.NewScrubbingWriter(&buf, scrubber, nil)
		queryVal := "synth-overflow-qtok-1122"
		line := "https://api.example.invalid/" + strings.Repeat("a", 9000) + "?api_key=" + queryVal + "&page=1\n"
		if _, err := io.WriteString(w, line[:8500]); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, line[8500:]); err != nil {
			t.Fatal(err)
		}
		w.Flush()
		got := buf.String()
		if strings.Contains(got, queryVal) || !strings.Contains(got, "api_key=***&page=1") {
			t.Fatalf("ScrubbingWriter leaked query token after long path: tail=%q", got[max(0, len(got)-80):])
		}
	})

	t.Run("long userinfo before host and query", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		w := sanitize.NewScrubbingWriter(&buf, scrubber, nil)
		queryVal := "synth-overflow-dsn-qtok-3344"
		line := "https://" + strings.Repeat("u", 9000) + "@api.example.invalid/v1?token=" + queryVal + "\n"
		if _, err := io.WriteString(w, line[:8500]); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, line[8500:]); err != nil {
			t.Fatal(err)
		}
		w.Flush()
		got := buf.String()
		if strings.Contains(got, queryVal) || strings.Contains(got, strings.Repeat("u", 32)) || !strings.Contains(got, "token=***") {
			t.Fatalf("ScrubbingWriter leaked query token after inLongDSN: got=%q", got)
		}
	})

	t.Run("oversized sensitive query value", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		w := sanitize.NewScrubbingWriter(&buf, scrubber, nil)
		hugeSecret := strings.Repeat("S", 9000)
		line := "https://api.example.invalid/v1?api_key=" + hugeSecret + "&next=ok\n"
		if _, err := io.WriteString(w, line[:8500]); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, line[8500:]); err != nil {
			t.Fatal(err)
		}
		w.Flush()
		got := buf.String()
		if strings.Contains(got, strings.Repeat("S", 32)) || !strings.Contains(got, "api_key=***&next=ok") {
			t.Fatalf("ScrubbingWriter leaked oversized query secret: got=%q", got)
		}
	})

	// 4. Relative URL with percent-encoded OAuth fragment (& and +) harvests raw and decoded tokens even after >64 KiB query.
	t.Run("relative raw fragment and non-shortcircuit harvest", func(t *testing.T) {
		t.Parallel()
		rawEncTok := "part1%26part2%2Bplus"
		decTok := "part1&part2+plus"
		rel, err := url.Parse("/callback?pad=" + strings.Repeat("z", 70000) + "#access_token=" + rawEncTok + "&state=ok")
		if err != nil {
			t.Fatal(err)
		}
		sink := make(map[string]struct{})
		sanitize.HarvestSecrets(rel, sink, "", unwrapTestMasked)
		if got := sanitize.ScrubSecrets("raw="+rawEncTok+" dec="+decTok, sink); strings.Contains(got, rawEncTok) || strings.Contains(got, decTok) {
			t.Fatalf("HarvestSecrets(relative RawFragment) leaked encoded or decoded token: %q", got)
		}
	})

	// 5. PathScrubber <tmp> replacement inside URL/DSN does not truncate trailing query/fragment scrubbing or writer state.
	t.Run("tmp placeholder inside URL preserves credential scrubbing", func(t *testing.T) {
		t.Parallel()
		tmpScrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: "/work/repo", TempDirs: []string{"/tmp/TestRun123"}})
		tokVal := "synth-after-tmp-tok-5566"
		rawURL := "https://api.example.invalid/v1?path=/tmp/TestRun123/f&api_key=" + tokVal
		if got := sanitize.ScrubTextMultiline(rawURL, tmpScrubber, nil); strings.Contains(got, tokVal) || !strings.Contains(got, "path=<tmp>/f&api_key=***") {
			t.Fatalf("ScrubTextMultiline(<tmp> in URL) = %q", got)
		}
		sqliteDSN := "sqlite://file:/tmp/TestRun123/db?password=" + tokVal
		if got := sanitize.SanitizeDocstring(sqliteDSN, tmpScrubber); strings.Contains(got, tokVal) || !strings.Contains(got, "<tmp>/db?password=***") {
			t.Fatalf("SanitizeDocstring(<tmp> in DSN) = %q", got)
		}
		var buf bytes.Buffer
		w := sanitize.NewScrubbingWriter(&buf, tmpScrubber, nil)
		longLine := "https://api.example.invalid/v1?path=/tmp/TestRun123/" + strings.Repeat("p", 9000) + "&api_key=" + tokVal + "&ok=1\n"
		if _, err := io.WriteString(w, longLine[:8500]); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, longLine[8500:]); err != nil {
			t.Fatal(err)
		}
		w.Flush()
		got := buf.String()
		if strings.Contains(got, tokVal) || !strings.Contains(got, "api_key=***&ok=1") {
			t.Fatalf("ScrubbingWriter(<tmp> in URL overflow) leaked token: tail=%q", got[max(0, len(got)-80):])
		}
	})
}
