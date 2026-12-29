package main

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLLMEndpoint(t *testing.T) {
	for _, tc := range []struct{ base, want string }{
		{"https://api.example.com", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com/", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com/v1", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com/v1/", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com/v1/chat/completions", "https://api.example.com/v1/chat/completions"},
		{" https://127.0.0.1:11434/v1?x=1 ", "https://127.0.0.1:11434/v1/chat/completions"},
	} {
		got, err := llmEndpoint(tc.base)
		if err != nil || got != tc.want {
			t.Errorf("%q => %q (%v), want %q", tc.base, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "ftp://example.com", "file:///etc/passwd", "https://user:pass@example.com", "not a url"} {
		if _, err := llmEndpoint(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// A bare host may be served with or without /v1, so both are tried.
func TestLLMEndpointCandidates(t *testing.T) {
	for _, tc := range []struct {
		base string
		want []string
	}{
		{"https://api.deepseek.com", []string{"https://api.deepseek.com/v1/chat/completions", "https://api.deepseek.com/chat/completions"}},
		{"https://api.deepseek.com/chat/completions", []string{"https://api.deepseek.com/chat/completions"}},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1", []string{"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions"}},
		{"https://host/openai", []string{"https://host/openai/chat/completions", "https://host/openai/v1/chat/completions"}},
	} {
		got, err := llmEndpoints(tc.base)
		if err != nil || len(got) != len(tc.want) {
			t.Fatalf("%q => %v (%v), want %v", tc.base, got, err, tc.want)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Errorf("%q candidate %d = %q, want %q", tc.base, i, got[i], tc.want[i])
			}
		}
	}
}

func TestCleanAnswer(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"AB12", "AB12"},
		{"  ab12\n", "ab12"},
		{"`AB12`", "AB12"},
		{"The code is AB12", "AB12"},
		{"验证码是 7K3D", "7K3D"},
		{"ＡＢ１２", "AB12"},
		{"wxyz", "wxyz"},
		{"答案：8f3k，请提交", "8f3k"},
		{"", ""},
		{"识别失败", ""},
	} {
		if got := cleanAnswer(tc.in); got != tc.want {
			t.Errorf("cleanAnswer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The course captcha is two Chinese characters, so the rule differs by kind.
// Only the first two characters are kept, as the reference implementation does.
func TestCleanCaptcha(t *testing.T) {
	for _, tc := range []struct {
		in   string
		kind int
		want string
	}{
		{"春风", captchaCourse, "春风"},
		{" 春风\n", captchaCourse, "春风"},
		{"春风。", captchaCourse, "春风"},
		{"**春风**", captchaCourse, "春风"},
		{"春", captchaCourse, ""},
		{"春风", captchaLogin, ""},
		{"AB12", captchaCourse, ""},
		{"AB12", captchaLogin, "AB12"},
		{"ＡＢ１２", captchaLogin, "AB12"},
		{"", captchaCourse, ""},
	} {
		if got := cleanCaptcha(tc.in, tc.kind); got != tc.want {
			t.Errorf("cleanCaptcha(%q, %d) = %q, want %q", tc.in, tc.kind, got, tc.want)
		}
	}
}

func TestSolveLLM(t *testing.T) {
	s := newSession(settings{ocrMode: ocrLLM, baseURL: "https://api.example.com/v1", llmKey: "secret-key", llmModel: "vision-model"}, func(string) {})
	var calls int
	var auth, body string
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		auth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		if r.Method != "POST" || r.URL.String() != "https://api.example.com/v1/chat/completions" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		return reply(r, `{"choices":[{"message":{"content":"The code is AB12"}}]}`), nil
	})
	got, err := s.solve(context.Background(), []byte("mock-image"), captchaLogin, 2)
	if err != nil || got != "AB12" {
		t.Fatal(got, err)
	}
	if auth != "Bearer secret-key" || !strings.Contains(body, "vision-model") || !strings.Contains(body, base64.StdEncoding.EncodeToString([]byte("mock-image"))) {
		t.Fatal("request not shaped as expected")
	}
	if strings.Contains(body, "mock-image\"") && !strings.Contains(body, "data:image/png;base64,") {
		t.Fatal("image not sent as data URL")
	}
	if calls < 1 || calls > 4 {
		t.Fatal("unexpected call count", calls)
	}
}

// The course captcha must keep the two characters a vision model reports.
func TestSolveLLMCourseCaptcha(t *testing.T) {
	s := newSession(settings{ocrMode: ocrLLM, baseURL: "https://api.example.com/v1", llmKey: "k", llmModel: "m"}, func(string) {})
	var body string
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		return reply(r, `{"choices":[{"message":{"content":"春风"}}]}`), nil
	})
	got, err := s.solve(context.Background(), []byte("img"), captchaCourse, 1)
	if err != nil || got != "春风" {
		t.Fatal(got, err)
	}
	if !strings.Contains(body, "两个汉字") {
		t.Fatal("course prompt not sent")
	}
}

func TestSolveLLMContentParts(t *testing.T) {
	s := newSession(settings{ocrMode: ocrLLM, baseURL: "https://api.example.com", llmKey: "k", llmModel: "m"}, func(string) {})
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return reply(r, `{"choices":[{"message":{"content":[{"type":"text","text":"7K3D"}]}}]}`), nil
	})
	got, err := s.solve(context.Background(), []byte("img"), captchaLogin, 1)
	if err != nil || got != "7K3D" {
		t.Fatal(got, err)
	}
}

// A wrong path answers 404, so the next candidate is tried.
func TestSolveLLMEndpointFallback(t *testing.T) {
	s := newSession(settings{ocrMode: ocrLLM, baseURL: "https://api.deepseek.com", llmKey: "k", llmModel: "m"}, func(string) {})
	var seen []string
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.URL.Path)
		if r.URL.Path == "/v1/chat/completions" {
			res := reply(r, `{"error":"not found"}`)
			res.StatusCode = 404
			return res, nil
		}
		return reply(r, `{"choices":[{"message":{"content":"春风"}}]}`), nil
	})
	got, err := s.solve(context.Background(), []byte("img"), captchaCourse, 1)
	if err != nil || got != "春风" {
		t.Fatal(got, err)
	}
	if len(seen) < 2 || seen[0] != "/v1/chat/completions" || seen[1] != "/chat/completions" {
		t.Fatal("fallback not attempted", seen)
	}
}

func TestSolveLLMFailures(t *testing.T) {
	s := newSession(settings{ocrMode: ocrLLM}, func(string) {})
	if _, err := s.solve(context.Background(), []byte("img"), captchaCourse, 1); err == nil || !strings.Contains(err.Error(), "大模型") {
		t.Fatal("missing configuration accepted", err)
	}
	s = newSession(settings{ocrMode: ocrLLM, baseURL: "https://api.example.com", llmKey: "topsecret", llmModel: "m"}, func(string) {})
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		res := reply(r, `{"error":{"message":"invalid api key"}}`)
		res.StatusCode = 401
		return res, nil
	})
	_, err := s.solve(context.Background(), []byte("img"), captchaCourse, 1)
	if err == nil || strings.Contains(err.Error(), "topsecret") || !strings.Contains(err.Error(), "大模型识别失败") {
		t.Fatal("provider failure not reported safely", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = s.solve(ctx, []byte("img"), captchaCourse, 1); err == nil {
		t.Fatal("cancel ignored")
	}
}

// A typed answer wins while recognition is still running.
func TestManualAnswerWins(t *testing.T) {
	s := newSession(settings{ocrMode: ocrLLM, baseURL: "https://api.example.com/v1", llmKey: "k", llmModel: "m"}, func(string) {})
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	// Keep offering the answer: an offer made before the task starts is
	// dropped on purpose, because it belongs to an earlier captcha.
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case s.manual <- "春风":
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	got, err := s.solve(context.Background(), []byte("img"), captchaCourse, 1)
	if err != nil || got != "春风" {
		t.Fatal(got, err)
	}
}

func TestLLMValidation(t *testing.T) {
	o := settings{kind: kindRequired, keys: "英语", user: "u", pass: "p", ocrMode: ocrLLM}
	if o.validate() == nil {
		t.Fatal("missing model configuration accepted")
	}
	o.baseURL, o.llmKey, o.llmModel = "https://api.example.com/v1", "k", "m"
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	o.baseURL = "ftp://example.com"
	if o.validate() == nil {
		t.Fatal("bad base url accepted")
	}
}
