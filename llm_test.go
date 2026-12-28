package main

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLLMEndpoint(t *testing.T) {
	for _, tc := range []struct{ base, want string }{
		{"https://api.example.com", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com/", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com/v1", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com/v1/", "https://api.example.com/v1/chat/completions"},
		{"https://api.example.com/v1/chat/completions", "https://api.example.com/v1/chat/completions"},
		{" http://127.0.0.1:11434/v1?x=1 ", "http://127.0.0.1:11434/v1/chat/completions"},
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
	got, err := s.solve(context.Background(), []byte("mock-image"), 16, 2)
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

func TestSolveLLMContentParts(t *testing.T) {
	s := newSession(settings{ocrMode: ocrLLM, baseURL: "https://api.example.com", llmKey: "k", llmModel: "m"}, func(string) {})
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return reply(r, `{"choices":[{"message":{"content":[{"type":"text","text":"7K3D"}]}}]}`), nil
	})
	got, err := s.solve(context.Background(), []byte("img"), 16, 1)
	if err != nil || got != "7K3D" {
		t.Fatal(got, err)
	}
}

func TestSolveLLMFailures(t *testing.T) {
	s := newSession(settings{ocrMode: ocrLLM}, func(string) {})
	if _, err := s.solve(context.Background(), []byte("img"), 16, 1); err == nil || !strings.Contains(err.Error(), "大模型") {
		t.Fatal("missing configuration accepted", err)
	}
	s = newSession(settings{ocrMode: ocrLLM, baseURL: "https://api.example.com", llmKey: "topsecret", llmModel: "m"}, func(string) {})
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		res := reply(r, `{"error":{"message":"invalid api key"}}`)
		res.StatusCode = 401
		return res, nil
	})
	_, err := s.solve(context.Background(), []byte("img"), 16, 1)
	if err == nil || strings.Contains(err.Error(), "topsecret") || !strings.Contains(err.Error(), "大模型识别失败") {
		t.Fatal("provider failure not reported safely", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = s.solve(ctx, []byte("img"), 16, 1); err == nil {
		t.Fatal("cancel ignored")
	}
}

func TestLLMValidation(t *testing.T) {
	o := settings{kind: 0, keys: "英语", user: "u", pass: "p", ocrMode: ocrLLM}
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
