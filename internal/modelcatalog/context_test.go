package modelcatalog

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEndpointIdentity(t *testing.T) {
	a := EndpointID("https://user:password@EXAMPLE.test/deploy/private/?key=secret#fragment")
	if !strings.HasPrefix(a, "https://example.test#") || strings.ContainsAny(strings.TrimPrefix(a, "https://example.test#"), "ghijklmnopqrstuvwxyz:/?@") {
		t.Fatal(a)
	}
	if a != EndpointID("https://example.test/deploy/private?key=secret") || a == EndpointID("https://example.test/deploy/other?key=secret") {
		t.Fatal("unstable or colliding deployment identity")
	}
}

func TestEndpointContext(t *testing.T) {
	const model = "shared"
	router, openai, custom := EndpointID("https://openrouter.ai/api/v1"), EndpointID("https://api.openai.com/v1"), EndpointID("http://localhost:8080/v1")
	overrides := map[string]map[string]int{custom: {model: 4096}}
	for _, tc := range []struct {
		endpoint       string
		listed         bool
		reported, want int
		source         string
	}{
		{router, true, 128000, 128000, "reported"}, {openai, true, 0, 0, "unknown"}, {custom, false, 0, 4096, "configured"}, {custom, true, 9000, 4096, "configured"},
	} {
		var list []Model
		if tc.listed {
			list = []Model{{ID: model, ContextLength: tc.reported}}
		}
		got := Resolve(list, tc.endpoint, model, overrides[tc.endpoint])
		if len(got) != 1 || got[0].ID != model || got[0].Endpoint != tc.endpoint || got[0].ContextLength != tc.want || got[0].ContextSource != tc.source {
			t.Fatalf("%+v: %+v", tc, got)
		}
		b, _ := json.Marshal(got[0])
		if tc.want == 0 && strings.Contains(string(b), "context_length") {
			t.Fatal(string(b))
		}
	}
}
