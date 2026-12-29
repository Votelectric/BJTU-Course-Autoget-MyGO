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

// Captcha kinds mirror the recognition provider's type ids: the login captcha
// is alphanumeric, the course-selection captcha is two Chinese characters.
const (
	captchaLogin  = 3
	captchaCourse = 16
)

const (
	coursePrompt = "图中是一个验证码，只输出图中的两个汉字。这两个字是一个语义连贯、现实中有意义的词语，不是两个无关的字。不要任何其他内容。"
	loginPrompt  = "识别这张验证码图片，只输出验证码字符。"
	loginSystem  = "你是验证码识别助手。只输出图片里的验证码字符本身，不要输出解释、标点或其他文字。"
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

// llmEndpoints accepts a bare host, a versioned base or a full endpoint and
// returns the OpenAI-compatible chat completions URLs to try, best first.
// A bare host may be served with or without the /v1 prefix, so both are kept.
func llmEndpoints(base string) ([]string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("大模型接口地址无效")
	}
	path := strings.TrimSuffix(u.Path, "/")
	var paths []string
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		paths = []string{path}
	case path == "":
		paths = []string{"/v1/chat/completions", "/chat/completions"}
	case strings.HasSuffix(path, "/v1"):
		paths = []string{path + "/chat/completions"}
	default:
		paths = []string{path + "/chat/completions", path + "/v1/chat/completions"}
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		v := *u
		v.Path, v.RawPath, v.RawQuery, v.Fragment = p, "", "", ""
		out = append(out, v.String())
	}
	return out, nil
}

// llmEndpoint is the preferred candidate, used for validation.
func llmEndpoint(base string) (string, error) {
	all, err := llmEndpoints(base)
	if err != nil {
		return "", err
	}
	return all[0], nil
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
var hanToken = regexp.MustCompile(`\p{Han}`)

func foldWidth(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E:
			return r - 0xFEE0
		case r == 0x3000:
			return ' '
		}
		return r
	}, text)
}

// cleanAnswer keeps only a plausible alphanumeric captcha token from free-form
// model output. Used for the login captcha.
func cleanAnswer(text string) string {
	t := strings.Trim(foldWidth(text), " \t\r\n`\"'“”‘’。，、；：！？.,;:!?()（）[]【】")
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

// cleanChinese keeps the first two Chinese characters. The course-selection
// captcha is always a two-character word, so anything else is a misread.
func cleanChinese(text string) string {
	chars := hanToken.FindAllString(foldWidth(text), -1)
	if len(chars) < 2 {
		return ""
	}
	return chars[0] + chars[1]
}

// cleanCaptcha applies the rule that matches the captcha being solved.
func cleanCaptcha(text string, kind int) string {
	if kind == captchaCourse {
		return cleanChinese(text)
	}
	return cleanAnswer(text)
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

// llmPayload shapes the request for the captcha being solved. The course
// captcha needs a prompt that states the expected shape, otherwise a general
// vision model answers with a description instead of the two characters.
func llmPayload(model string, img []byte, kind int) map[string]any {
	image := map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageDataURL(img)}}
	if kind == captchaCourse {
		return map[string]any{
			"model":       strings.TrimSpace(model),
			"temperature": 0.01,
			"max_tokens":  10,
			"messages": []any{map[string]any{"role": "user", "content": []any{
				image,
				map[string]any{"type": "text", "text": coursePrompt},
			}}},
		}
	}
	return map[string]any{
		"model":       strings.TrimSpace(model),
		"temperature": 0,
		"max_tokens":  32,
		"messages": []any{
			map[string]any{"role": "system", "content": loginSystem},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": loginPrompt},
				image,
			}},
		},
	}
}

// Only the captcha image and the prompt leave the machine; credentials stay local.
func (s *session) solveLLM(ctx context.Context, img []byte, kind, count int) (string, error) {
	if miss := s.ocrMissing(); miss != "" {
		return "", errors.New(miss)
	}
	endpoints, err := llmEndpoints(s.baseURL)
	if err != nil {
		return "", err
	}
	if len(img) == 0 {
		return "", errors.New("验证码图片为空")
	}
	payload, err := json.Marshal(llmPayload(s.llmModel, img, kind))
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
			for _, endpoint := range endpoints {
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
					// A wrong path is reported as 404/405; try the next candidate.
					if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed {
						break
					}
					if res.StatusCode >= 500 || err != nil {
						continue
					}
					if res.StatusCode == 200 && len(out.Choices) > 0 {
						answer = cleanCaptcha(llmText(out.Choices[0].Message.Content), kind)
					}
					return
				}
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
