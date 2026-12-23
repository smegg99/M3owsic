// internal/ask/ask_test.go

package ask

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type answer struct {
	Word string `json:"word"`
}

var wordSchema = Object(map[string]any{"word": map[string]any{"type": "string"}})

// server answers every request and keeps the last body.
func server(t *testing.T, status int, reply string) (last *map[string]any) {
	t.Helper()
	last = new(map[string]any)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(last); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(s.Close)
	t.Setenv("ANTHROPIC_BASE_URL", s.URL)
	return last
}

func message(stop, text string) string {
	body, _ := json.Marshal(map[string]any{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "m", "stop_reason": stop,
		"content": []any{map[string]any{"type": "text", "text": text}},
		"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
	})
	return string(body)
}

func TestAskSendsTheSchema(t *testing.T) {
	body := server(t, http.StatusOK, message("end_turn", `{"word":"hi"}`))
	var out answer
	err := New("key", "claude-haiku-5-5").Ask(t.Context(), Request{System: "s", Prompt: "p", Schema: wordSchema}, &out)
	if err != nil || out.Word != "hi" {
		t.Fatalf("got %+v, %v", out, err)
	}
	sent := *body
	config, _ := sent["output_config"].(map[string]any)
	format, _ := config["format"].(map[string]any)
	schema, _ := format["schema"].(map[string]any)
	if sent["model"] != "claude-haiku-5-5" || sent["max_tokens"] != 16000.0 || config["effort"] != "low" {
		t.Errorf("sent %v", sent)
	}
	if format["type"] != "json_schema" || schema["additionalProperties"] != false || len(schema["required"].([]any)) != 1 {
		t.Errorf("schema %v", format)
	}
}

func TestAskErrors(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		reply  string
		want   error
	}{
		"bad key":   {http.StatusUnauthorized, `{"type":"error","error":{"type":"authentication_error","message":"x"}}`, ErrNoAccess},
		"forbidden": {http.StatusForbidden, `{"type":"error","error":{"type":"permission_error","message":"x"}}`, ErrNoAccess},
		"refusal":   {http.StatusOK, message("refusal", ""), ErrRefused},
		"cut off":   {http.StatusOK, message("max_tokens", `{"wo`), ErrTooLong},
	} {
		server(t, c.status, c.reply)
		if err := New("key", "m").Ask(t.Context(), Request{Schema: wordSchema}, new(answer)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestAskWithoutCredentials(t *testing.T) {
	server(t, http.StatusOK, message("end_turn", `{"word":"hi"}`))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE", "ANTHROPIC_CONFIG_DIR"} {
		t.Setenv(name, "")
	}
	if err := New("", "m").Ask(t.Context(), Request{Schema: wordSchema}, new(answer)); !errors.Is(err, ErrNoAccess) {
		t.Errorf("got %v, want ErrNoAccess", err)
	}
}

func TestAskBehindALoginPage(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>Welcome to the hotel</html>"))
	}))
	t.Cleanup(s.Close)
	t.Setenv("ANTHROPIC_BASE_URL", s.URL)
	err := New("key", "m").Ask(t.Context(), Request{Schema: wordSchema}, new(answer))
	if err == nil || errors.Is(err, ErrNoAccess) {
		t.Errorf("got %v", err)
	}
}

func TestAskOfflineIsNotAnAccessProblem(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	err := New("key", "m").Ask(t.Context(), Request{Schema: wordSchema}, new(answer))
	if err == nil || errors.Is(err, ErrNoAccess) {
		t.Errorf("got %v", err)
	}
}

func TestKeyOfTheConfigWins(t *testing.T) {
	var sent http.Header
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = r.Header
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"m","type":"model"}`))
	}))
	defer s.Close()
	t.Setenv("ANTHROPIC_BASE_URL", s.URL)
	t.Setenv("ANTHROPIC_CONFIG_DIR", t.TempDir())
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "other")
			if err := New("mine", "m").Check(t.Context()); err != nil {
				t.Fatal(err)
			}
			all := sent.Get("Authorization") + sent.Get("X-Api-Key")
			if !strings.Contains(all, "mine") || strings.Contains(all, "other") {
				t.Errorf("sent %q", all)
			}
		})
	}
}

func TestBetter(t *testing.T) {
	for _, c := range []struct {
		model, than string
		want        bool
	}{
		{Models[2].ID, Models[1].ID, true},
		{Models[0].ID, Models[1].ID, false},
		{Models[1].ID, Models[1].ID, false},
		{"other", "", true},
		{"other", Models[0].ID, false},
		{Models[0].ID, "other", false},
	} {
		if Better(c.model, c.than) != c.want {
			t.Errorf("Better(%q, %q) = %v", c.model, c.than, !c.want)
		}
	}
}
