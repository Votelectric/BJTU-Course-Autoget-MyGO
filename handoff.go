package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// The school uses an empty GET form. In this case the browser replaces
// the action query with an empty one. Do not guess at new fields or POSTs.
func handoffTarget(doc *html.Node) (string, string, error) {
	var redirect, fallback *html.Node
	invalid := errors.New("MIS 教务模块的跳转表单不符合预期，请从学校门户打开教务系统")
	for _, f := range tags(doc, "form") {
		if attr(f, "id") == "redirect" {
			if redirect != nil {
				return "", "", invalid
			}
			redirect = f
		}
		if fallback == nil && strings.HasPrefix(attr(f, "action"), aa+"/") {
			fallback = f
		}
	}
	f := redirect
	if f == nil {
		f = fallback
	}
	if f == nil {
		return "", "", invalid
	}
	target := strings.TrimSpace(attr(f, "action"))
	if !strings.HasPrefix(target, aa+"/") {
		return "", "", invalid
	}
	u, err := url.Parse(target)
	if err != nil || !allowed(u) {
		return "", "", invalid
	}
	if method := strings.TrimSpace(attr(f, "method")); method != "" && !strings.EqualFold(method, "get") {
		return "", "", invalid
	}
	for n := range f.Descendants() {
		if n.Type == html.ElementNode && attr(n, "name") != "" && (n.Data == "input" || n.Data == "select" || n.Data == "textarea") {
			return "", "", invalid
		}
	}
	label := "MIS 跳转表单 · GET · 无字段"
	if redirect == nil {
		label += " · 备用表单"
	}
	if u.RawQuery != "" {
		label += " · 已用空查询替换原参数"
	}
	u.RawQuery = ""
	u.ForceQuery = true
	u.Fragment = ""
	return u.String(), label, nil
}

// Return fixed, non-identifying categories only. Never retain or quote the
// response, URL, cookies, error IDs, or the contents of script/style tags.
func forbiddenSummary(resp *http.Response) string {
	const maxRead = 64 << 10
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxRead))
	if err != nil {
		return "403 响应读取失败"
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return "403 空响应，未说明原因"
	}
	z := html.NewTokenizer(bytes.NewReader(b))
	var body strings.Builder
	hidden := false
	for {
		typ := z.Next()
		if typ == html.ErrorToken {
			break
		}
		switch typ {
		case html.StartTagToken, html.EndTagToken:
			name, _ := z.TagName()
			switch strings.ToLower(string(name)) {
			case "script", "style", "template", "noscript":
				hidden = typ == html.StartTagToken
			}
		case html.TextToken:
			if !hidden {
				body.Write(z.Text())
			}
		}
	}
	text := strings.ToLower(strings.Join(strings.Fields(body.String()), " "))
	hints := []struct {
		label string
		terms []string
	}{
		{"响应提示 CSRF 校验失败", []string{"csrf verification failed", "csrf token missing", "csrf cookie not set", "csrf验证失败", "csrf校验失败"}},
		{"响应提示登录状态或认证票据失效", []string{"重新登录", "重新登陆", "登录状态已失效", "会话失效", "登录超时", "票据已过期", "无效票据", "ticket expired", "invalid ticket", "session expired"}},
		{"响应提示需使用校园网", []string{"校园网内访问", "仅限校园网", "仅限校内", "请使用校园网", "非校园网"}},
		{"响应提示访问频率受限", []string{"请求过于频繁", "访问过于频繁", "请求频繁", "too many requests", "rate limit exceeded"}},
		{"响应提示访问受限，需联系学校确认", []string{"访问被拦截", "请求已被拦截", "访问被阻断", "请求被拦截", "访问受限", "访问异常", "请求被阻止", "request blocked", "security policy", "automated access", "unusual traffic"}},
		{"响应提到账户或权限限制", []string{"无权访问", "没有访问权限", "无访问权限", "权限不足", "账号被禁用", "用户不存在", "未授权访问", "not authorized to access"}},
	}
	for _, h := range hints {
		for _, term := range h.terms {
			if strings.Contains(text, term) {
				return h.label
			}
		}
	}
	switch {
	case text == "":
		return "403 无可见说明，未说明原因"
	case strings.Contains(text, "403 forbidden") || strings.Contains(text, "access denied") || text == "forbidden":
		return "通用拒绝访问页面，未说明具体原因"
	default:
		return "403 未说明可识别的原因，请向教务支持核实"
	}
}

func validateLanding(page string) error {
	if !strings.HasPrefix(page, aa+"/") {
		return errors.New("教务系统关联失败")
	}
	u, err := url.Parse(page)
	if err != nil {
		return errors.New("教务系统跳转地址格式错误")
	}
	if strings.TrimRight(u.Path, "/") == "/client/login" {
		return errors.New("AA 返回登录页，尚未建立教务会话")
	}
	return nil
}
