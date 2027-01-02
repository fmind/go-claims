// Package httpseq wraps net/http handlers and transports to record execution-grounded
// sequence diagrams on top of [claims.Sequence.Call].
//
// Separating net/http middleware from the root [github.com/fmind/go-claims] package
// keeps core test binaries free of net/http and mime while proving that protocol
// adapters compose cleanly on top of the public [claims.Sequence.Call] primitive.
//
// Note: [WrapTransport] completes its message when response headers arrive from
// RoundTrip, while [WrapHandler] completes after ServeHTTP returns. Avoid sharing
// one [claims.Sequence] across both sides of the same asynchronous TCP hop when
// streaming via [http.Flusher] or writing bodies larger than socket buffers.
package httpseq

import (
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fmind/go-claims"
)

var (
	errAborted    = errors.New("request aborted")
	errHTTPStatus = errors.New("http error status")
)

// Option configures request or response label formatting for [WrapHandler] and [WrapTransport].
type Option func(*options)

type options struct {
	labelRequest  func(*http.Request) string
	labelResponse func(status int, header http.Header) string
}

// WithRequestLabel overrides how HTTP requests are labeled on sequence arrows
// (for example to normalize dynamic REST IDs, live content slugs, or dates for
// deterministic reports, or to label JSON-RPC/MCP methods).
// Returning an empty string falls back to the default label.
func WithRequestLabel(fn func(*http.Request) string) Option {
	return func(o *options) {
		o.labelRequest = fn
	}
}

// WithResponseLabel overrides how HTTP responses are labeled on sequence return arrows.
// Returning an empty string falls back to the default label.
func WithResponseLabel(fn func(status int, header http.Header) string) Option {
	return func(o *options) {
		o.labelResponse = fn
	}
}

func buildOptions(opts []Option) options {
	var cfg options
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// panicError preserves raw non-error panic values on an exported field so
// claims.Sequence.Call harvests MaskedValue, sensitive struct fields, and DSNs
// without flattening them into strings first.
type panicError struct {
	Val any
}

func (e panicError) Error() string {
	return fmt.Sprintf("panic: %v", e.Val)
}

func panicToError(rval any) error {
	if err, ok := rval.(error); ok {
		return fmt.Errorf("panic: %w", err)
	}
	return panicError{Val: rval}
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	if !w.wroteHeader && (code < 100 || code >= 200 || code == http.StatusSwitchingProtocols) {
		w.status = code
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCaptureWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

type flusherStatusCaptureWriter struct {
	*statusCaptureWriter
	flusher http.Flusher
}

func (w *flusherStatusCaptureWriter) Flush() {
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
	}
	w.flusher.Flush()
}

func wrapStatusWriter(w http.ResponseWriter) (http.ResponseWriter, *statusCaptureWriter) {
	sw := &statusCaptureWriter{ResponseWriter: w}
	if fl, ok := w.(http.Flusher); ok {
		return &flusherStatusCaptureWriter{statusCaptureWriter: sw, flusher: fl}, sw
	}
	return sw, sw
}

type patternResolver interface {
	Handler(*http.Request) (http.Handler, string)
}

func formatDefaultRequestLabel(req *http.Request, resolvedPattern string) string {
	if req == nil {
		return "HTTP /"
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	pat := strings.TrimSpace(req.Pattern)
	if pat == "" {
		pat = strings.TrimSpace(resolvedPattern)
	}
	if pat != "" {
		if strings.ContainsRune(pat, ' ') {
			return pat
		}
		return method + " " + pat
	}
	reqPath := "/"
	if req.URL != nil && req.URL.Path != "" {
		reqPath = req.URL.Path
	}
	return method + " " + reqPath
}

func formatRequestLabel(req *http.Request, next http.Handler, cfg options) string {
	if cfg.labelRequest != nil && req != nil {
		if custom := strings.TrimSpace(cfg.labelRequest(req)); custom != "" {
			return custom
		}
	}
	var resolvedPattern string
	if req != nil && req.URL != nil && strings.TrimSpace(req.Pattern) == "" {
		if pr, ok := next.(patternResolver); ok {
			_, resolvedPattern = pr.Handler(req)
		}
	}
	return formatDefaultRequestLabel(req, resolvedPattern)
}

func formatResponseLabel(status int, header http.Header, cfg options) string {
	if status == 0 {
		status = http.StatusOK
	}
	if cfg.labelResponse != nil {
		if custom := strings.TrimSpace(cfg.labelResponse(status, header)); custom != "" {
			return custom
		}
	}
	label := strconv.Itoa(status)
	if header != nil {
		if mediaType, _, err := mime.ParseMediaType(header.Get("Content-Type")); err == nil && mediaType != "" {
			label += " " + mediaType
		}
	}
	return label
}

func redactAuthHeaderValue(seq *claims.Sequence, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	seq.Redact(trimmed)
	scheme, creds, hasSpace := strings.Cut(trimmed, " ")
	if !hasSpace {
		return
	}
	creds = strings.TrimSpace(creds)
	if creds == "" {
		return
	}
	seq.Redact(creds)
	if strings.EqualFold(scheme, "basic") {
		if decoded, err := base64.StdEncoding.DecodeString(creds); err == nil && len(decoded) > 0 {
			decStr := string(decoded)
			seq.Redact(decStr)
			if u, pw, ok := strings.Cut(decStr, ":"); ok {
				if u != "" {
					seq.Redact(u)
				}
				if pw != "" {
					seq.Redact(pw)
				}
			}
		}
	}
}

func redactCookieValue(seq *claims.Sequence, val string) {
	val = strings.TrimSpace(val)
	if val == "" {
		return
	}
	seq.Redact(val)
	if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
		if unquoted := val[1 : len(val)-1]; unquoted != "" {
			seq.Redact(unquoted)
		}
	}
}

func redactCookieList(seq *claims.Sequence, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	seq.Redact(trimmed)
	for part := range strings.SplitSeq(trimmed, ";") {
		if _, val, ok := strings.Cut(strings.TrimSpace(part), "="); ok {
			redactCookieValue(seq, val)
		}
	}
}

func redactSetCookieValue(seq *claims.Sequence, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	seq.Redact(trimmed)
	first, _, _ := strings.Cut(trimmed, ";")
	if _, val, ok := strings.Cut(strings.TrimSpace(first), "="); ok {
		redactCookieValue(seq, val)
	}
}

func redactHeaders(seq *claims.Sequence, header http.Header) {
	if seq == nil || len(header) == 0 {
		return
	}
	seq.Harvest(header)
	for k, vals := range header {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "authorization", "proxy-authorization":
			for _, v := range vals {
				redactAuthHeaderValue(seq, v)
			}
		case "cookie":
			for _, v := range vals {
				redactCookieList(seq, v)
			}
		case "set-cookie":
			for _, v := range vals {
				redactSetCookieValue(seq, v)
			}
		case "location", "referer":
			for _, v := range vals {
				if u, err := url.Parse(strings.TrimSpace(v)); err == nil && u != nil {
					seq.Harvest(u)
				}
			}
		}
	}
}

func redactRequestCredentials(seq *claims.Sequence, req *http.Request) {
	if seq == nil || req == nil {
		return
	}
	if req.URL != nil {
		seq.Harvest(req.URL)
	}
	redactHeaders(seq, req.Header)
}

// WrapHandler wraps next so every real HTTP request and response handled during the test
// is recorded into seq between client and server. When seq is nil, next is returned unchanged.
func WrapHandler(seq *claims.Sequence, client, server string, next http.Handler, opts ...Option) http.Handler {
	if seq == nil || next == nil {
		return next
	}
	if strings.TrimSpace(client) == "" || strings.TrimSpace(server) == "" {
		// Fail closed synchronously on the caller goroutine via Sequence.Call validation.
		seq.Call(client, server, "http")
		return next
	}
	cfg := buildOptions(opts)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redactRequestCredentials(seq, r)
		done := seq.Call(client, server, formatRequestLabel(r, next, cfg))
		wrappedW, sw := wrapStatusWriter(w)
		panicked := true
		defer func() {
			if panicked {
				redactHeaders(seq, sw.Header())
				if rval := recover(); rval != nil {
					done("panic", panicToError(rval))
					panic(rval)
				}
				done("aborted", errAborted)
			}
		}()
		next.ServeHTTP(wrappedW, r)
		redactHeaders(seq, sw.Header())
		var statusErr error
		if sw.status >= 400 {
			statusErr = errHTTPStatus
		}
		done(formatResponseLabel(sw.status, sw.Header(), cfg), statusErr)
		panicked = false
	})
}

type roundTripper struct {
	seq    *claims.Sequence
	client string
	server string
	next   http.RoundTripper
	cfg    options
}

func (rt *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	redactRequestCredentials(rt.seq, req)
	done := rt.seq.Call(rt.client, rt.server, formatRequestLabel(req, nil, rt.cfg))
	panicked := true
	defer func() {
		if panicked {
			if rval := recover(); rval != nil {
				done("panic", panicToError(rval))
				panic(rval)
			}
			done("aborted", errAborted)
		}
	}()
	resp, err := rt.next.RoundTrip(req)
	if err != nil {
		done("transport error", err)
		panicked = false
		return nil, err
	}
	if resp == nil {
		done("nil response", errAborted)
		panicked = false
		return resp, nil
	}
	redactHeaders(rt.seq, resp.Header)
	var statusErr error
	if resp.StatusCode >= 400 {
		statusErr = errHTTPStatus
	}
	done(formatResponseLabel(resp.StatusCode, resp.Header, rt.cfg), statusErr)
	panicked = false
	return resp, nil
}

// CloseIdleConnections forwards idle connection cleanup to the underlying transport when supported.
func (rt *roundTripper) CloseIdleConnections() {
	type closeIdler interface {
		CloseIdleConnections()
	}
	if ci, ok := rt.next.(closeIdler); ok {
		ci.CloseIdleConnections()
	}
}

func newDefaultTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// WrapTransport wraps next so every real HTTP client round trip performed during the test
// is recorded into seq between client and server. When seq is nil, next is returned unchanged.
// When next is nil, a fresh isolated [http.Transport] with default timeouts and
// proxy-from-environment settings is used.
func WrapTransport(seq *claims.Sequence, client, server string, next http.RoundTripper, opts ...Option) http.RoundTripper {
	if seq == nil {
		return next
	}
	if next == nil {
		next = newDefaultTransport()
	}
	if strings.TrimSpace(client) == "" || strings.TrimSpace(server) == "" {
		// Fail closed synchronously on the caller goroutine via Sequence.Call validation.
		seq.Call(client, server, "http")
		return next
	}
	return &roundTripper{seq: seq, client: client, server: server, next: next, cfg: buildOptions(opts)}
}
