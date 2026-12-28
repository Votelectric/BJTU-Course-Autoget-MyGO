package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	ocrProvider = 0
	ocrLLM      = 1
)

// ocrMissing reports the missing recognizer configuration, if any.
func (s *session) ocrMissing() string {
	if s.ocrMode == ocrLLM {
		if strings.TrimSpace(s.baseURL) == "" || strings.TrimSpace(s.llmKey) == "" || strings.TrimSpace(s.llmModel) == "" {
			return "请填写大模型接口地址、密钥和模型名称"
		}
		return ""
	}
	if strings.TrimSpace(s.api) == "" || s.secret == "" {
		return "请填写图鉴账号及密码"
	}
	return ""
}

// llmEndpoint accepts a bare host, a versioned base or a full endpoint and
// always resolves to an OpenAI-compatible chat completions URL.
func llmEndpoint(base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("大模型接口地址无效")
	}
	path := strings.TrimSuffix(u.Path, "/")
	if path == "" {
		path = "/v1"
	}
	if !strings.HasSuffix(path, "/chat/completions") {
		path += "/chat/completions"
	}
	u.Path, u.RawPath, u.RawQuery, u.Fragment = path, "", "", ""
	return u.String(), nil
}

func imageDataURL(img []byte) string {
	mime := http.DetectContentType(img)
	if !strings.HasPrefix(mime, "image/") {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img)
}

var answerToken = regexp.MustCompile(`[A-Za-z0-9]{3,8}`)
var answerExact = regexp.MustCompile(`^[A-Za-z0-9]{3,8}$`)

// cleanAnswer keeps only a plausible captcha token from free-form model output.
func cleanAnswer(text string) string {
	t := strings.Map(func(r rune) rune {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E:
			return r - 0xFEE0
		case r == 0x3000:
			return ' '
		}
		return r
	}, text)
	t = strings.Trim(t, " \t\r\n`\"'“”‘’。，、；：！？.,;:!?()（）[]【】")
	if answerExact.MatchString(t) {
		return t
	}
	tokens := answerToken.FindAllString(t, -1)
	for _, tok := range tokens {
		if strings.ContainsAny(tok, "0123456789") {
			return tok
		}
	}
	for _, tok := range tokens {
		if len(tok) >= 4 && len(tok) <= 6 {
			return tok
		}
	}
	if len(tokens) > 0 {
		return tokens[len(tokens)-1]
	}
	return ""
}

// llmText reads both the plain string and the content-part forms.
func llmText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct{ Type, Text string }
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			if p.Text != "" {
				b.WriteString(p.Text)
				b.WriteString("\n")
			}
		}
		return b.String()
	}
	return ""
}

// Only the captcha image and the prompt leave the machine; credentials stay local.
func (s *session) solveLLM(ctx context.Context, img []byte, count int) (string, error) {
	if miss := s.ocrMissing(); miss != "" {
		return "", errors.New(miss)
	}
	endpoint, err := llmEndpoint(s.baseURL)
	if err != nil {
		return "", err
	}
	if len(img) == 0 {
		return "", errors.New("验证码图片为空")
	}
	payload, err := json.Marshal(map[string]any{
		"model":       strings.TrimSpace(s.llmModel),
		"temperature": 0,
		"max_tokens":  32,
		"messages": []any{
			map[string]any{"role": "system", "content": "你是验证码识别助手。只输出图片里的验证码字符本身，不要输出解释、标点或其他文字。"},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": "识别这张验证码图片，只输出验证码字符。"},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageDataURL(img)}},
			}},
		},
	})
	if err != nil {
		return "", errors.New("大模型请求构造失败")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan string, count)
	for range count {
		go func() {
			answer := ""
			defer func() { results <- answer }()
			for range 2 {
				if ctx.Err() != nil {
					return
				}
				req, _ := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(payload))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(s.llmKey))
				res, err := s.ocr.Do(req)
				if err != nil {
					continue
				}
				var out struct {
					Choices []struct {
						Message struct {
							Content json.RawMessage `json:"content"`
						} `json:"message"`
					} `json:"choices"`
				}
				err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&out)
				res.Body.Close()
				if res.StatusCode >= 500 || err != nil {
					continue
				}
				if res.StatusCode == 200 && len(out.Choices) > 0 {
					answer = cleanAnswer(llmText(out.Choices[0].Message.Content))
				}
				return
			}
		}()
	}
	for range count {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case a := <-results:
			if a != "" {
				return a, nil
			}
		}
	}
	return "", errors.New("大模型识别失败，请检查接口地址、密钥、模型名称和网络")
}
