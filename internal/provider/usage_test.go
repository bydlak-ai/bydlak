package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/provider/anthropic"
	"github.com/bydlak-ai/bydlak/internal/provider/google"
	"github.com/bydlak-ai/bydlak/internal/provider/openai"
)

func TestStreamUsageProvenance(t *testing.T) {
	tests := []struct {
		name    string
		adapter string
		frames  []string
		want    *core.Usage
	}{
		{"OpenAI without usage", "openai", []string{
			`{"choices":[{"delta":{"content":"hello"}}],"usage":null}`, `{"usage":{}}`,
		}, nil},
		{"OpenAI reported zero differs from null", "openai", []string{
			`{"choices":[{"delta":{"content":"hello"}}]}`,
			`{"usage":{"prompt_tokens":0,"completion_tokens":null,"prompt_tokens_details":{"cached_tokens":0},"completion_tokens_details":{"reasoning_tokens":0}}}`,
		}, &core.Usage{Reported: &core.ReportedUsage{PromptTokens: new(0), CacheReadTokens: new(0), ReasoningTokens: new(0)}}},
		{"OpenRouter inclusive totals and account charge", "openrouter", []string{
			`{"choices":[{"delta":{"content":"hello"},"finish_reason":"stop"}]}`,
			`{"usage":{"prompt_tokens":194,"completion_tokens":12,"total_tokens":206,"prompt_tokens_details":{"cached_tokens":50,"cache_write_tokens":100},"completion_tokens_details":{"reasoning_tokens":8},"cost":0.000000123456789123,"cost_details":{"upstream_inference_cost":19}}}`,
			`{"usage":{}}`,
		}, &core.Usage{PromptTokens: 194, CompletionTokens: 12, TotalTokens: 206, CachedPromptTokens: 50, Reported: &core.ReportedUsage{
			PromptTokens: new(194), CompletionTokens: new(12), TotalTokens: new(206), CacheReadTokens: new(50), CacheWriteTokens: new(100), ReasoningTokens: new(8),
			Cost: &core.ReportedCost{Amount: "0.000000123456789123", Unit: "openrouter_credit"},
		}}},
		{"Compatible endpoint cost only and unknown unit", "openai", []string{
			`{"choices":[{"delta":{"content":"hello"}}]}`, `{"usage":{"cost":0,"cost_details":{"upstream_inference_cost":19}}}`,
		}, &core.Usage{Reported: &core.ReportedUsage{Cost: &core.ReportedCost{Amount: "0"}}}},
		{"Malformed optional cost does not drop content or tokens", "openai", []string{
			`{"choices":[{"delta":{"content":"hello"}}],"usage":{"completion_tokens":3,"cost":"not a number"}}`,
		}, &core.Usage{CompletionTokens: 3, Reported: &core.ReportedUsage{CompletionTokens: new(3)}}},
		{"Anthropic without usage", "anthropic", []string{
			`{"type":"message_start","message":{"usage":{}}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}`,
			`{"type":"message_delta","usage":null}`, `{"type":"message_stop"}`,
		}, nil},
		{"Anthropic start output is not final usage", "anthropic", []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":1,"cache_read_input_tokens":0}}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}`, `{"type":"message_stop"}`,
		}, &core.Usage{Reported: &core.ReportedUsage{UncachedPromptTokens: new(0), CacheReadTokens: new(0)}}},
		{"Anthropic cumulative deltas and disjoint cache", "anthropic", []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":11,"output_tokens":1,"cache_read_input_tokens":17,"cache_creation_input_tokens":3}}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}`,
			`{"type":"message_delta","usage":{"output_tokens":4}}`,
			`{"type":"message_delta","usage":{"input_tokens":12,"output_tokens":20,"output_tokens_details":{"thinking_tokens":7}}}`,
			`{"type":"message_delta","usage":{"server_tool_use":{"web_search_requests":1}}}`, `{"type":"message_stop"}`,
		}, &core.Usage{PromptTokens: 32, CompletionTokens: 20, TotalTokens: 52, CachedPromptTokens: 17, Reported: &core.ReportedUsage{
			UncachedPromptTokens: new(12), CompletionTokens: new(20), CacheReadTokens: new(17), CacheWriteTokens: new(3), ReasoningTokens: new(7),
		}}},
		{"OpenRouter Messages reports account charge independently of upstream cost", "openrouter-messages", []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":5}}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}`,
			`{"type":"message_delta","usage":{"output_tokens":2,"cost":0,"cost_details":{"upstream_inference_cost":0.01}}}`, `{"type":"message_stop"}`,
		}, &core.Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7, Reported: &core.ReportedUsage{
			UncachedPromptTokens: new(5), CompletionTokens: new(2), Cost: &core.ReportedCost{Amount: "0", Unit: "openrouter_credit"},
		}}},
		{"Gemini without usage", "google", []string{
			`{"candidates":[{"content":{"parts":[{"text":"hello"}]}}],"usageMetadata":null}`, `{"usageMetadata":{}}`,
		}, nil},
		{"Gemini explicit zero", "google", []string{
			`{"candidates":[{"content":{"parts":[{"text":"hello"}]}}],"usageMetadata":{"candidatesTokenCount":0,"totalTokenCount":0,"cachedContentTokenCount":0}}`,
		}, &core.Usage{Reported: &core.ReportedUsage{CandidateTokens: new(0), TotalTokens: new(0), CacheReadTokens: new(0)}}},
		{"Gemini cumulative counts and separate thoughts and tool input", "google", []string{
			`{"candidates":[{"content":{"parts":[{"text":"hello"}]}}],"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":40,"candidatesTokenCount":2,"totalTokenCount":102}}`,
			`{"usageMetadata":{"candidatesTokenCount":10,"thoughtsTokenCount":7,"toolUsePromptTokenCount":3,"totalTokenCount":120}}`,
		}, &core.Usage{PromptTokens: 100, CompletionTokens: 10, TotalTokens: 120, CachedPromptTokens: 40, Reported: &core.ReportedUsage{
			PromptTokens: new(100), CandidateTokens: new(10), TotalTokens: new(120), CacheReadTokens: new(40), ReasoningTokens: new(7), ToolUsePromptTokens: new(3),
		}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.adapter == "google" {
				tc.frames = append(tc.frames, `{"candidates":[{"finishReason":"STOP"}]}`)
			}
			out := streamFixture(t, tc.adapter, tc.frames)
			var text string
			var final *core.LLMChunk
			for chunk := range out {
				if final != nil || chunk.Err != nil || (!chunk.Done && chunk.Usage != nil) {
					t.Fatalf("unexpected chunk: %+v", chunk)
				}
				text += chunk.ContentDelta
				if chunk.Done {
					final = &chunk
				}
			}
			if final == nil || text != "hello" {
				t.Fatalf("final=%+v, content=%q", final, text)
			}
			if !reflect.DeepEqual(final.Usage, tc.want) {
				got, _ := json.Marshal(final.Usage)
				want, _ := json.Marshal(tc.want)
				t.Fatalf("usage = %s; want %s", got, want)
			}
		})
	}
}

func TestNativeStreamTruncationNeverReleasesToolCalls(t *testing.T) {
	for _, tc := range []struct{ adapter, call, end string }{
		{"anthropic", `{"type":"content_block_start","content_block":{"type":"tool_use","id":"a","name":"write"}}`, `{"type":"message_stop"}`},
		{"google", `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"write","args":{}}}]}}]}`, `{"candidates":[{"finishReason":"STOP"}]}`},
	} {
		t.Run(tc.adapter, func(t *testing.T) {
			for _, complete := range []bool{false, true} {
				frames := []string{tc.call}
				if complete {
					frames = append(frames, tc.end)
				}
				var final core.LLMChunk
				for chunk := range streamFixture(t, tc.adapter, frames) {
					final = chunk
				}
				if !final.Done || (complete && (final.Err != nil || len(final.ToolCalls) != 1)) ||
					(!complete && (!errors.Is(final.Err, io.ErrUnexpectedEOF) || len(final.ToolCalls) != 0)) {
					t.Fatalf("complete=%v: %+v", complete, final)
				}
			}
		})
	}
}

func streamFixture(t *testing.T, adapter string, frames []string) <-chan core.LLMChunk {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range frames {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
		}
		if adapter == "openai" || adapter == "openrouter" {
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	var provider ports.LLMProvider
	switch adapter {
	case "openai":
		provider = openai.New(srv.URL)
	case "openrouter", "openrouter-messages":
		client := srv.Client()
		client.Transport = localTransport{host: srv.Listener.Addr().String(), delegate: client.Transport}
		if adapter == "openrouter" {
			provider = openai.New("https://openrouter.ai/api/v1", openai.WithHTTPClient(client))
		} else {
			provider = anthropic.New("https://openrouter.ai/api", anthropic.WithHTTPClient(client))
		}
	case "anthropic":
		provider = anthropic.New(srv.URL)
	case "google":
		provider = google.New(srv.URL)
	default:
		t.Fatalf("unknown adapter %q", adapter)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	out, err := provider.Stream(ctx, core.LLMRequest{Model: "unlisted-model", Stream: true})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type localTransport struct {
	host     string
	delegate http.RoundTripper
}

func (tr localTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.URL.Host, r.URL.Scheme = tr.host, "http"
	return tr.delegate.RoundTrip(r)
}

func TestLegacyUsageJSON(t *testing.T) {
	const legacy = `{"PromptTokens":12,"CompletionTokens":4,"TotalTokens":16,"CachedPromptTokens":6}`
	var usage core.Usage
	if err := json.Unmarshal([]byte(legacy), &usage); err != nil || usage.Reported != nil {
		t.Fatalf("decoding legacy usage: %+v, %v", usage, err)
	}
	if data, err := json.Marshal(usage); err != nil || string(data) != legacy {
		t.Fatalf("encoding legacy usage: %s, %v", data, err)
	}
}
