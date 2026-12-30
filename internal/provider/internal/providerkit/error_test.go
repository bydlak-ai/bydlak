package providerkit

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/ports"
)

func TestParseRetryAfter(t *testing.T) {
	cases := []struct {
		val  string
		want time.Duration
	}{
		{"", 0},
		{"5", 5 * time.Second},
		{"0", 0},
		{"-3", 0},
		{"  12 ", 12 * time.Second},
		{"Wed, 21 Oct 2025 07:28:00 GMT", 0}, // HTTP-date form not parsed; falls back to backoff
		{"garbage", 0},
	}
	for _, c := range cases {
		h := http.Header{}
		if c.val != "" {
			h.Set("Retry-After", c.val)
		}
		if got := ParseRetryAfter(h); got != c.want {
			t.Errorf("Retry-After %q: got %v, want %v", c.val, got, c.want)
		}
	}
}

func TestNonOKErrorClassifies(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"7"}},
		Body:       io.NopCloser(strings.NewReader("rate limited")),
	}
	err := NonOKError("openai", resp)
	var pe *ports.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("NonOKError should return *ports.ProviderError, got %T", err)
	}
	if pe.StatusCode != 429 {
		t.Errorf("StatusCode = %d, want 429", pe.StatusCode)
	}
	if !pe.Retryable() {
		t.Error("429 should be retryable")
	}
	if pe.RetryAfter != 7*time.Second {
		t.Errorf("RetryAfter = %v, want 7s", pe.RetryAfter)
	}
}

func TestTransportErrorIsRetryable(t *testing.T) {
	err := TransportError("anthropic", errors.New("connection reset"))
	var pe *ports.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("TransportError should return *ports.ProviderError, got %T", err)
	}
	if pe.StatusCode != 0 || !pe.Retryable() {
		t.Errorf("transport error should have status 0 and be retryable, got status %d retryable %v", pe.StatusCode, pe.Retryable())
	}
}

func TestNonOKErrorQuotaExhaustedIsNotRetryable(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		wantRetry bool
		wantQuota bool
	}{
		{"429 budget exceeded", http.StatusTooManyRequests, `{"error":{"message":"team budget exceeded"}}`, false, true},
		{"429 insufficient_quota", http.StatusTooManyRequests, `{"error":{"code":"insufficient_quota"}}`, false, true},
		{"402 payment required", http.StatusPaymentRequired, `not enough credit`, false, true},
		{"403 plan_required", http.StatusForbidden, `{"error":{"code":"plan_required"}}`, false, true},
		{"429 transient rate limit", http.StatusTooManyRequests, `{"error":{"code":"rate_limit_exceeded"}}`, true, false},
		{"429 gemini per-minute quota", http.StatusTooManyRequests, `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"You exceeded your current quota, please check your plan and billing details.","details":[{"retryDelay":"12s"}]}}`, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: tc.status,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}
			err := NonOKError("openai", resp)
			var pe *ports.ProviderError
			if !errors.As(err, &pe) {
				t.Fatalf("expected *ports.ProviderError, got %T", err)
			}
			if pe.QuotaExceeded != tc.wantQuota {
				t.Errorf("status %d body %q: QuotaExceeded = %v, want %v", tc.status, tc.body, pe.QuotaExceeded, tc.wantQuota)
			}
			if got := pe.Retryable(); got != tc.wantRetry {
				t.Errorf("status %d body %q: Retryable() = %v, want %v", tc.status, tc.body, got, tc.wantRetry)
			}
		})
	}
}

type splitReader [][]byte

func (s *splitReader) Read(p []byte) (int, error) {
	if len(*s) == 0 {
		return 0, io.EOF
	}
	n := copy(p, (*s)[0])
	(*s)[0] = (*s)[0][n:]
	if len((*s)[0]) == 0 {
		*s = (*s)[1:]
	}
	return n, nil
}

func TestReadSnippetReadsAcrossChunks(t *testing.T) {
	r := splitReader{[]byte(`{"error":`), []byte(`{"message":"monthly budget exceeded"}}`)}
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{},
		Body:       io.NopCloser(&r),
	}
	var pe *ports.ProviderError
	if !errors.As(NonOKError("openai", resp), &pe) || !pe.QuotaExceeded || pe.Retryable() {
		t.Fatalf("expected split 429 budget error to be non-retryable quota error, got %+v", pe)
	}
}
