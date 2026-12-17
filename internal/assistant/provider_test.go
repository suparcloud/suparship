package assistant

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestProviders(t *testing.T) {
	for _, name := range []string{"openai", "claude"} {
		t.Run(name, func(t *testing.T) {
			c := Config{Providers: []Provider{{Name: name, Model: "test-model", Key: "private-key"}}, Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				var p map[string]any
				if err := json.Unmarshal(b, &p); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(b), "private-key") {
					t.Fatal("key leaked into request body")
				}
				if p["model"] != "test-model" {
					t.Fatal(p)
				}
				reply := `{"message":"Review this form","fieldsJSON":""}`
				var body string
				if name == "openai" {
					if r.URL.String() != "https://api.openai.com/v1/responses" || r.Header.Get("Authorization") != "Bearer private-key" || p["store"] != false {
						t.Fatal("incorrect OpenAI configuration")
					}
					encoded, _ := json.Marshal(reply)
					body = `{"status":"completed","output":[{"content":[{"type":"output_text","text":` + string(encoded) + `}]}]}`
				} else {
					if r.URL.String() != "https://api.anthropic.com/v1/messages" || r.Header.Get("x-api-key") != "private-key" || r.Header.Get("anthropic-version") == "" {
						t.Fatal("incorrect Claude configuration")
					}
					body = `{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"reply","input":` + reply + `}]}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
			result, err := c.Generate(context.Background(), name, []Message{{Role: "user", Content: "Help"}}, map[string]string{"name": "web"})
			if err != nil || result.Message != "Review this form" {
				t.Fatalf("%+v %v", result, err)
			}
			public, _ := json.Marshal(c.Providers)
			if strings.Contains(string(public), "private-key") {
				t.Fatal("key exposed by status")
			}
		})
	}
}
func TestProviderFailures(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
	}{{"upstream", `{"error":"private-key"}`, 401}, {"truncated", `{"status":"incomplete","output":[]}`, 200}, {"refusal", `{"status":"completed","output":[{"content":[{"type":"refusal","refusal":"no"}]}]}`, 200}, {"malformed", `not json`, 200}} {
		t.Run(test.name, func(t *testing.T) {
			c := Config{Providers: []Provider{{Name: "openai", Model: "m", Key: "k"}}, Client: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}, nil
			})}}
			_, err := c.Generate(context.Background(), "openai", nil, nil)
			if err == nil || strings.Contains(err.Error(), "private-key") {
				t.Fatalf("unsafe error: %v", err)
			}
		})
	}
}
func TestFromEnvRequiresExplicitModelAndKey(t *testing.T) {
	t.Setenv("SUPARSHIP_ASSISTANT_OPENAI_API_KEY", "key")
	t.Setenv("SUPARSHIP_ASSISTANT_OPENAI_MODEL", "")
	t.Setenv("SUPARSHIP_ASSISTANT_CLAUDE_API_KEY", "")
	if len(FromEnv().Providers) != 0 {
		t.Fatal("incomplete configuration enabled")
	}
	t.Setenv("SUPARSHIP_ASSISTANT_OPENAI_MODEL", "chosen-model")
	if len(FromEnv().Providers) != 1 {
		t.Fatal("provider missing")
	}
}
