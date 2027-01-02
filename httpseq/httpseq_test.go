package httpseq_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fmind/go-claims/httpseq"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestWrapHandlerAndTransportGuardBranches(t *testing.T) {
	t.Parallel()

	called := false
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	wrapped := httpseq.WrapHandler(nil, "Client", "API", h)
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.invalid/ping", nil))
	if !called || rec.Code != http.StatusNoContent {
		t.Fatalf("nil-sequence WrapHandler got called=%v code=%d", called, rec.Code)
	}
	if got := httpseq.WrapHandler(nil, "", "API", h); got == nil {
		t.Fatal("expected passthrough handler")
	}

	rt := roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	wrappedRT := httpseq.WrapTransport(nil, "Client", "Upstream", rt)
	resp, err := wrappedRT.RoundTrip(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.invalid/up", nil))
	if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("nil-sequence WrapTransport got resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()
	if got := httpseq.WrapTransport(nil, "Client", "", rt); got == nil {
		t.Fatal("expected passthrough RoundTripper")
	}
}

func runTempHTTPSeqTest(tb testing.TB, testSrc string) (output string, exitCode int) {
	tb.Helper()
	wd, err := os.Getwd()
	if err != nil {
		tb.Fatal(err)
	}
	repo := filepath.Clean(filepath.Join(wd, ".."))
	dir := tb.TempDir()
	goMod := "module example.com/httpseqdemo\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n\nreplace github.com/fmind/go-claims => " + repo + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "claim_http_test.go"), []byte(testSrc), 0o644); err != nil {
		tb.Fatal(err)
	}
	cmd := exec.CommandContext(tb.Context(), "go", "test", "-json", "-count=1", "./...")
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return out.String(), exitErr.ExitCode()
		}
		tb.Fatalf("go test error: %v\n%s", err, out.String())
	}
	return out.String(), 0
}

func TestWrapHandlerAndTransportLiveSubmodule(t *testing.T) {
	t.Parallel()

	t.Run("captures 1xx, 4xx/5xx error status, Flusher, URL Basic auth creds, and structured panic secrets", func(t *testing.T) {
		t.Parallel()
		testSrc := `package demo_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

type rtFn func(*http.Request) (*http.Response, error)

func (fn rtFn) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

type secretPanic struct {
	APIKey string
}

func TestHTTPSeqIsolatedHandlerAndTransport(t *testing.T) {
	(claims.Module{Slug: "http", Title: "HTTP"}).Test(t, claims.Spec{
		ID:    "HSEQ-1",
		Title: "Captures handler-only 1xx, 500 error status, Flusher, Basic auth creds, and structured panic secrets",
	}, func(c *claims.C) {
		handlerSeq := c.Sequence(claims.SequenceSpec{Group: "http", Title: "Handler only"})

		mux := http.NewServeMux()
		mux.HandleFunc("GET /early", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(` + "`{\"ok\":true}`" + `))
		})
		mux.HandleFunc("GET /flush", func(w http.ResponseWriter, _ *http.Request) {
			rc := http.NewResponseController(w)
			if err := rc.Flush(); err != nil {
				c.Fatalf("ResponseController.Flush failed: %v", err)
			}
			_, _ = w.Write([]byte("streamed"))
		})
		mux.HandleFunc("GET /err", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		})

		wrapped := httpseq.WrapHandler(handlerSeq, "HandlerClient", "HandlerServer", mux)
		for _, p := range []string{"/early", "/flush", "/err"} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://"+"synth-basic-user-7711:"+"x"+"@example.invalid"+p, nil)
			wrapped.ServeHTTP(rec, req)
		}

		// Handler panic with non-error struct containing sensitive field must harvest secret and re-panic.
		panicHandler := httpseq.WrapHandler(handlerSeq, "HandlerClient", "PanicServer", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(secretPanic{APIKey: "synth-handler-panic-val-9911"})
		}))
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			panicHandler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodPost, "https://example.invalid/panic", nil))
		}()
		if recovered == nil {
			c.Fatal("expected handler panic to re-panic")
		}

		// Transport-only sequence covers transport errors, 404 status errors, and panics.
		rtSeq := c.Sequence(claims.SequenceSpec{Group: "http", Title: "Transport only"})
		errRT := httpseq.WrapTransport(rtSeq, "Caller", "Broken", rtFn(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp: connection refused")
		}))
		reqErr := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://"+"svc:"+"synth-httpseq-pw-123"+"@example.invalid/fail", nil)
		if _, err := errRT.RoundTrip(reqErr); err == nil || !strings.Contains(err.Error(), "connection refused") {
			c.Fatalf("expected transport error, got %v", err)
		}
		notFoundRT := httpseq.WrapTransport(rtSeq, "Caller", "Edge", rtFn(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: http.NoBody}, nil
		}))
		resp, err := notFoundRT.RoundTrip(httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://example.invalid/missing", nil))
		if err != nil {
			c.Fatal(err)
		}
		_ = resp.Body.Close()

		panicRT := httpseq.WrapTransport(rtSeq, "Caller", "Abort", rtFn(func(*http.Request) (*http.Response, error) {
			panic(claims.Mask("synth-rt-panic-val-4455"))
		}))
		func() {
			defer func() { _ = recover() }()
			_, _ = panicRT.RoundTrip(httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://example.invalid/abort", nil))
		}()

		c.Note("checked synth-basic-user-7711 synth-httpseq-pw-123 synth-handler-panic-val-9911 synth-rt-panic-val-4455")
	})
}
`
		got, code := runTempHTTPSeqTest(t, testSrc)
		if code != 0 {
			t.Fatalf("go test failed (code %d):\n%s", code, got)
		}
		for _, secret := range []string{
			"synth-basic-user-7711",
			"synth-httpseq-pw-123",
			"synth-handler-panic-val-9911",
			"synth-rt-panic-val-4455",
		} {
			if strings.Contains(got, secret) {
				t.Fatalf("secret %q leaked in go test -json:\n%s", secret, got)
			}
		}
		for _, want := range []string{
			"HandlerServer",
			"201 application/json",
			`\"label\":\"500 text/plain\",\"status\":\"failed\"`,
			`\"label\":\"404 application/json\",\"status\":\"failed\"`,
			`\"label\":\"panic\",\"status\":\"failed\"`,
			"transport error",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("go test -json output missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("blank client or server with non-nil sequence fails closed", func(t *testing.T) {
		t.Parallel()
		testSrc := `package demo_test

import (
	"net/http"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

func TestBlankParticipants(t *testing.T) {
	(claims.Module{Slug: "httpbad", Title: "HTTPBad"}).Test(t, claims.Spec{
		ID:    "HSEQ-BAD",
		Title: "Blank participant fails closed",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "http", Title: "Bad"})
		_ = httpseq.WrapHandler(seq, "", "Server", http.NotFoundHandler())
	})
}
`
		got, code := runTempHTTPSeqTest(t, testSrc)
		if code == 0 || !strings.Contains(got, "from, to, and message are required") {
			t.Fatalf("expected blank participant fail-closed error (code=%d):\n%s", code, got)
		}
	})

	t.Run("percent-encoded URL userinfo credentials are scrubbed even outside full DSN", func(t *testing.T) {
		t.Parallel()
		testSrc := `package demo_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

type rtFn func(*http.Request) (*http.Response, error)

func (f rtFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEncodedUserinfoScrubbed(t *testing.T) {
	(claims.Module{Slug: "httpenc", Title: "HTTPEnc"}).Test(t, claims.Spec{
		ID:    "HSEQ-ENC",
		Title: "Encoded URL userinfo credentials scrub cleanly",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "http", Title: "Encoded userinfo"})
		rawPw := "demo-pw@99:slash"
		encodedPw := "demo-pw%4099%3Aslash"
		rt := httpseq.WrapTransport(seq, "Caller", "API", rtFn(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("echo encoded " + encodedPw)
		}))
		req := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://example.invalid/auth", nil)
		req.URL.User = url.UserPassword("svcuser", rawPw)
		_, _ = rt.RoundTrip(req)
		c.Note("note echoed " + encodedPw + " and " + req.URL.User.String())
	})
}
`
		got, code := runTempHTTPSeqTest(t, testSrc)
		if code != 0 {
			t.Fatalf("go test failed (code=%d):\n%s", code, got)
		}
		for _, leaked := range []string{"demo-pw@99:slash", "demo-pw%4099%3Aslash"} {
			if strings.Contains(got, leaked) {
				t.Fatalf("encoded URL password %q leaked in output:\n%s", leaked, got)
			}
		}
	})

	t.Run("nil response from custom RoundTripper completes sequence call without panicking", func(t *testing.T) {
		t.Parallel()
		testSrc := `package demo_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

type rtFn func(*http.Request) (*http.Response, error)

func (f rtFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNilResp(t *testing.T) {
	(claims.Module{Slug: "nilresp", Title: "NilResp"}).Test(t, claims.Spec{
		ID:    "HSEQ-NIL",
		Title: "Nil response from RoundTripper is handled cleanly",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "http", Title: "Nil response"})
		rt := httpseq.WrapTransport(seq, "Caller", "API", rtFn(func(*http.Request) (*http.Response, error) {
			return nil, nil
		}))
		resp, err := rt.RoundTrip(httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://example.invalid/empty", nil))
		if resp != nil || err != nil {
			c.Fatalf("expected nil, nil, got %v, %v", resp, err)
		}
	})
}
`
		got, code := runTempHTTPSeqTest(t, testSrc)
		if code != 0 {
			t.Fatalf("go test failed on nil response (code=%d):\n%s", code, got)
		}
		if !strings.Contains(got, "nil response") {
			t.Fatalf("expected nil response sequence return in attr stream:\n%s", got)
		}
	})

	t.Run("redacts query tokens, Authorization, Cookie, Set-Cookie, defaults nil transport, and supports custom labels", func(t *testing.T) {
		t.Parallel()
		testSrc := `package demo_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

func TestHTTPSeqQueryHeaderRedactionAndOptions(t *testing.T) {
	(claims.Module{Slug: "httpsec", Title: "HTTPSec"}).Test(t, claims.Spec{
		ID:    "HSEQ-SEC",
		Title: "Query tokens, auth headers, cookies, nil transport default, and label hooks work cleanly",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "httpsec", Title: "Authenticated API flow"})
		qSecret := "synth-query-key-9012"
		bearerSecret := "synth-bearer-value-44444"
		basicPw := "synth-basic-pw-7890"
		cookieSecret := "synth-cookie-val-1122"
		setCookieSecret := "synth-setcookie-val-3344"

		mux := http.NewServeMux()
		mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, _ *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: setCookieSecret})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{}"))
		})
		wrappedMux := httpseq.WrapHandler(seq, "Edge", "OrdersAPI", mux)

		req := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/orders/99?api_key="+qSecret, nil)
		req.Header.Set("Authorization", "Bearer "+bearerSecret)
		req.Header.Set("Cookie", "session="+cookieSecret)
		wrappedMux.ServeHTTP(httptest.NewRecorder(), req)

		// Unmatched path on wrapped mux falls back cleanly to URL path without panicking.
		req404 := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/missing/42", nil)
		wrappedMux.ServeHTTP(httptest.NewRecorder(), req404)

		basicHdr := "Basic " + base64.StdEncoding.EncodeToString([]byte("svc:"+basicPw))
		reqBasic := httptest.NewRequestWithContext(c.Context(), http.MethodPost, "https://api.example.invalid/mcp", nil)
		reqBasic.Header.Set("Authorization", basicHdr)
		mcpHandler := httpseq.WrapHandler(seq, "Client", "MCP", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
			httpseq.WithRequestLabel(func(*http.Request) string { return "MCP tools/call" }),
			httpseq.WithResponseLabel(func(int, http.Header) string { return "200 ok" }),
		)
		mcpHandler.ServeHTTP(httptest.NewRecorder(), reqBasic)

		// WrapTransport with nil next uses a fresh isolated http.Transport instead of returning nil.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()
		rtSeq := c.Sequence(claims.SequenceSpec{Group: "httpsec", Title: "Default transport"})
		rt := httpseq.WrapTransport(rtSeq, "Client", "Loopback", nil)
		if rt == nil {
			c.Fatal("WrapTransport(nil) returned nil")
		}
		client := &http.Client{Transport: rt}
		r, err := http.NewRequestWithContext(c.Context(), http.MethodGet, srv.URL+"/ping?token="+url.QueryEscape(qSecret), nil)
		if err != nil {
			c.Fatal(err)
		}
		resp, err := client.Do(r)
		if err != nil {
			c.Fatal(err)
		}
		_ = resp.Body.Close()

		c.Note("echo " + qSecret + " " + bearerSecret + " " + basicPw + " " + cookieSecret + " " + setCookieSecret)
	})
}
`
		got, code := runTempHTTPSeqTest(t, testSrc)
		if code != 0 {
			t.Fatalf("go test failed (code=%d):\n%s", code, got)
		}
		for _, secret := range []string{
			"synth-query-key-9012",
			"synth-bearer-value-44444",
			"synth-basic-pw-7890",
			"synth-cookie-val-1122",
			"synth-setcookie-val-3344",
		} {
			if strings.Contains(got, secret) {
				t.Fatalf("secret %q leaked in httpseq output:\n%s", secret, got)
			}
		}
		for _, want := range []string{"GET /orders/{id}", "GET /missing/42", "MCP tools/call", "200 ok", "GET /ping"} {
			if !strings.Contains(got, want) {
				t.Fatalf("httpseq output missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "/orders/99") {
			t.Fatalf("httpseq output leaked raw parameterized URL path /orders/99:\n%s", got)
		}
	})

	t.Run("harvests acronym/plural/digit headers, strict+metadata headers, Location/Referer URLs, fragments, and closes call on WithResponseLabel panic", func(t *testing.T) {
		t.Parallel()
		testSrc := `package demo_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

type rtFn func(*http.Request) (*http.Response, error)

func (f rtFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHTTPSeqHarvestParityAndResponseLabelPanic(t *testing.T) {
	(claims.Module{Slug: "httpadv", Title: "HTTPAdv"}).Test(t, claims.Spec{
		ID:    "HSEQ-ADV",
		Title: "Harvests acronym/plural headers, Location/Referer URLs, and handles WithResponseLabel panics",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "httpadv", Title: "Advanced HTTP harvesting"})
		csrf := "synth-csrf-val-1111"
		apiKeys := "synth-apikeys-val-2222"
		pwStatus := "synth-pwstatus-val-3333"
		locTok := "synth-loc-tok-4444"
		refFrag := "synth-ref-frag-5555"
		encFragRaw := "synth-frag-p1%26p2%2B77"
		encFragDec := "synth-frag-p1&p2+77"
		quotedCookie := "synth-quoted-ck-8888"
		quotedSetCookie := "synth-quoted-sck-9999"
		panicSecret := "synth-resplabel-panic-6666"

		h := httpseq.WrapHandler(seq, "Client", "Server", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/callback?token="+locTok+"#access_token="+encFragRaw)
			w.Header().Set("Set-Cookie", "sid=\""+quotedSetCookie+"\"; HttpOnly")
			w.WriteHeader(http.StatusFound)
		}))
		req := httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/auth?token1="+csrf, nil)
		req.Header.Set("X-CSRFToken", csrf)
		req.Header.Set("X-API-Keys", apiKeys)
		req.Header.Set("X-Password-Status", pwStatus)
		req.Header.Set("Cookie", "sid=\""+quotedCookie+"\"")
		req.Header.Set("Referer", "https://app.example.invalid/login#access_token="+refFrag)
		h.ServeHTTP(httptest.NewRecorder(), req)

		panicH := httpseq.WrapHandler(seq, "Client", "RespLabelPanic", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}), httpseq.WithResponseLabel(func(int, http.Header) string {
			panic(claims.Mask(panicSecret))
		}))
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			panicH.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/boom", nil))
		}()
		if recovered == nil {
			c.Fatal("expected WithResponseLabel panic to re-panic")
		}

		rtPanic := httpseq.WrapTransport(seq, "Client", "RTLabelPanic", rtFn(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}), httpseq.WithResponseLabel(func(int, http.Header) string {
			panic("rt-label-boom")
		}))
		func() {
			defer func() { recovered = recover() }()
			_, _ = rtPanic.RoundTrip(httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/rtboom", nil))
		}()
		if recovered == nil {
			c.Fatal("expected WrapTransport WithResponseLabel panic to re-panic")
		}

		c.Note("echo " + csrf + " " + apiKeys + " " + pwStatus + " " + locTok + " " + refFrag + " " + encFragRaw + " " + encFragDec + " " + quotedCookie + " " + quotedSetCookie + " " + panicSecret)
	})
}
`
		got, code := runTempHTTPSeqTest(t, testSrc)
		if code != 0 {
			t.Fatalf("go test failed (code=%d):\n%s", code, got)
		}
		for _, secret := range []string{
			"synth-csrf-val-1111",
			"synth-apikeys-val-2222",
			"synth-pwstatus-val-3333",
			"synth-loc-tok-4444",
			"synth-ref-frag-5555",
			"synth-frag-p1%26p2%2B77",
			"synth-frag-p1&p2+77",
			"synth-quoted-ck-8888",
			"synth-quoted-sck-9999",
			"synth-resplabel-panic-6666",
		} {
			if strings.Contains(got, secret) {
				t.Fatalf("secret %q leaked in httpseq output:\n%s", secret, got)
			}
		}
		if strings.Count(got, `\"label\":\"panic\",\"status\":\"failed\"`) < 2 {
			t.Fatalf("expected both WithResponseLabel panics to close sequence calls with failed panic return:\n%s", got)
		}
	})

	t.Run("WrapTransport forwards CloseIdleConnections to underlying transport", func(t *testing.T) {
		t.Parallel()
		testSrc := `package demo_test

import (
	"net/http"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

type closeableRT struct {
	closed bool
}

func (c *closeableRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

func (c *closeableRT) CloseIdleConnections() {
	c.closed = true
}

type plainRT struct{}

func (plainRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

func TestWrapTransportCloseIdleConnections(t *testing.T) {
	(claims.Module{Slug: "httpclose", Title: "HTTPClose"}).Test(t, claims.Spec{
		ID:    "HSEQ-CLOSE",
		Title: "WrapTransport forwards CloseIdleConnections cleanly",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "httpclose", Title: "Close idle"})
		inner := &closeableRT{}
		client := &http.Client{Transport: httpseq.WrapTransport(seq, "Client", "API", inner)}
		req, err := http.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/ping", nil)
		if err != nil {
			c.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			c.Fatal(err)
		}
		_ = resp.Body.Close()
		client.CloseIdleConnections()
		if !inner.closed {
			c.Fatal("WrapTransport did not forward CloseIdleConnections to underlying transport")
		}

		// Calling CloseIdleConnections on a wrapped plain RoundTripper or default transport must not panic.
		(&http.Client{Transport: httpseq.WrapTransport(seq, "Client", "Plain", plainRT{})}).CloseIdleConnections()
		(&http.Client{Transport: httpseq.WrapTransport(seq, "Client", "Default", nil)}).CloseIdleConnections()
	})
}
`
		got, code := runTempHTTPSeqTest(t, testSrc)
		if code != 0 {
			t.Fatalf("CloseIdleConnections test failed (code=%d):\n%s", code, got)
		}
	})

	t.Run("preserves HEAD method, tab patterns, subtree paths, redirects, skips custom Handler duck-typing, and harvests WithRequestLabel panics", func(t *testing.T) {
		t.Parallel()
		testSrc := `package demo_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/httpseq"
)

type customDuckHandler struct {
	handlerCalls int
}

func (h *customDuckHandler) Handler(*http.Request) (http.Handler, string) {
	h.handlerCalls++
	return h, "GET /should-not-be-called"
}

func (h *customDuckHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

type stubRT struct{}

func (stubRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

func TestHTTPSeqMuxPatternEdgeCasesAndRequestLabelPanic(t *testing.T) {
	(claims.Module{Slug: "httpedge", Title: "HTTPEdge"}).Test(t, claims.Spec{
		ID:    "HSEQ-EDGE",
		Title: "ServeMux pattern resolution handles HEAD, subtrees, redirects, custom handlers, and panics safely",
	}, func(c *claims.C) {
		seq := c.Sequence(claims.SequenceSpec{Group: "httpedge", Title: "Mux pattern edge cases"})
		reqPanicVal := "synth-reqlabel-panic-5511"
		rtPanicVal := "synth-rtlabel-panic-6622"

		mux := http.NewServeMux()
		mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		mux.HandleFunc("GET\t/tab/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		mux.HandleFunc("GET /items/{id}/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		mux.HandleFunc("/dir/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

		wrapped := httpseq.WrapHandler(seq, "Client", "Mux", mux)

		// HEAD against GET pattern keeps HEAD method.
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodHead, "https://api.example.invalid/orders/99", nil))
		// Tab-separated Go 1.22 pattern strips method cleanly.
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/tab/55", nil))
		// Catch-all "/" and subtree "/api/" do not collapse distinct paths.
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/about", nil))
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/api/users", nil))
		// Trailing-slash redirect (/dir -> /dir/) and unclean path redirect (/a/../orders/99) preserve request paths.
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/dir", nil))
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/a/../orders/99", nil))
		// Trailing-slash wildcard pattern normalizes exact depth, preserves redirect and sub-path.
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/items/7/", nil))
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/items/7", nil))
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/items/7/extra", nil))

		// Custom handler with Handler(*http.Request) method is never duck-typed.
		duck := &customDuckHandler{}
		httpseq.WrapHandler(seq, "Client", "Duck", duck).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/duck", nil))
		if duck.handlerCalls != 0 {
			c.Fatalf("expected custom Handler method not to be called, got %d", duck.handlerCalls)
		}

		// WithRequestLabel panics harvest secrets before re-panicking.
		panicH := httpseq.WrapHandler(seq, "Client", "ReqPanic", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}), httpseq.WithRequestLabel(func(*http.Request) string {
			panic(claims.Mask(reqPanicVal))
		}))
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			panicH.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/panic", nil))
		}()
		if recovered == nil {
			c.Fatal("expected WithRequestLabel handler panic to re-panic")
		}

		panicRT := httpseq.WrapTransport(seq, "Client", "RTPanic", stubRT{}, httpseq.WithRequestLabel(func(*http.Request) string {
			panic(claims.Mask(rtPanicVal))
		}))
		func() {
			defer func() { recovered = recover() }()
			_, _ = panicRT.RoundTrip(httptest.NewRequestWithContext(c.Context(), http.MethodGet, "https://api.example.invalid/rtpanic", nil))
		}()
		if recovered == nil {
			c.Fatal("expected WithRequestLabel transport panic to re-panic")
		}

		c.Note("echo " + reqPanicVal + " " + rtPanicVal)
	})
}
`
		got, code := runTempHTTPSeqTest(t, testSrc)
		if code != 0 {
			t.Fatalf("mux edge cases test failed (code=%d):\n%s", code, got)
		}
		for _, want := range []string{
			"HEAD /orders/{id}",
			"GET /tab/{id}",
			"GET /about",
			"GET /api/users",
			"GET /dir",
			"GET /a/../orders/99",
			"GET /items/{id}/",
			"GET /items/7",
			"GET /items/7/extra",
			"GET /duck",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("httpseq edge-case output missing %q:\n%s", want, got)
			}
		}
		for _, forbid := range []string{
			"GET /orders/{id}",
			"GET GET",
			"should-not-be-called",
			"synth-reqlabel-panic-5511",
			"synth-rtlabel-panic-6622",
		} {
			if strings.Contains(got, forbid) {
				t.Fatalf("httpseq edge-case output unexpectedly contained %q:\n%s", forbid, got)
			}
		}
	})
}
