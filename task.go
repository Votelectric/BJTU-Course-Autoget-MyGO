package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// manualWindow is how long an operator gets to type an answer after automatic
// recognition has failed.
const manualWindow = 5 * time.Second

// Only captcha images and the separate recognition account go to the provider.
func (s *session) solve(ctx context.Context, img []byte, kind, count int) (result string, err error) {
	if s.show != nil {
		started := time.Now()
		s.show(img, kind, "识别中", 0)
		defer func() {
			if result == "" {
				resultText := "识别失败"
				s.show(img, kind, resultText, time.Since(started))
			} else {
				s.show(img, kind, result, time.Since(started))
			}
		}()
	}
	if s.manual == nil {
		return s.recognize(ctx, img, kind, count)
	}
	// Drop an answer typed for an earlier captcha.
drain:
	for {
		select {
		case <-s.manual:
		default:
			break drain
		}
	}
	type outcome struct {
		answer string
		err    error
	}
	auto := make(chan outcome, 1)
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		answer, err := s.recognize(rctx, img, kind, count)
		auto <- outcome{answer, err}
	}()
	// Whichever arrives first wins, so a slow model cannot cost a seat.
	var autoErr error
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case o := <-auto:
		if o.err == nil && o.answer != "" {
			return o.answer, nil
		}
		autoErr = o.err
	case typed := <-s.manual:
		if answer := cleanCaptcha(typed, kind); answer != "" {
			s.report("使用手动输入的验证码")
			return answer, nil
		}
	}
	// Recognition failed; give the operator a short window to answer by hand.
	timer := time.NewTimer(manualWindow)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case typed := <-s.manual:
		if answer := cleanCaptcha(typed, kind); answer != "" {
			s.report("使用手动输入的验证码")
			return answer, nil
		}
	case <-timer.C:
	}
	if autoErr != nil {
		return "", autoErr
	}
	return "", errors.New("识别失败")
}

func (s *session) recognize(ctx context.Context, img []byte, kind, count int) (string, error) {
	if s.ocrMode == ocrLLM {
		return s.solveLLM(ctx, img, kind, count)
	}
	return s.solveProvider(ctx, img, kind, count)
}

func (s *session) solveProvider(ctx context.Context, img []byte, kind, count int) (string, error) {
	data, _ := json.Marshal(map[string]any{"username": s.api, "password": s.secret, "image": base64.StdEncoding.EncodeToString(img), "typeid": kind})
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
				req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.ttshitu.com/predict", bytes.NewReader(data))
				req.Header.Set("Content-Type", "application/json")
				res, err := s.ocr.Do(req)
				if err != nil {
					continue
				}
				var obj struct {
					Success bool
					Data    struct{ Result string }
				}
				err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&obj)
				res.Body.Close()
				if res.StatusCode >= 500 || err != nil {
					continue
				}
				if res.StatusCode == 200 && obj.Success {
					answer = strings.TrimSpace(obj.Data.Result)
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
	return "", errors.New("图鉴识别失败，请检查账号、余额和网络")
}

type ticket struct {
	key, answer string
	created     time.Time
	err         error
}

// Count from the refresh request, including image download and recognition.
const ticketLifetime = time.Minute - 5*time.Second

var errTicketExpired = errors.New("验证码已超过 55 秒，未提交")

func (t ticket) usable() bool {
	return t.key != "" && t.answer != "" && t.err == nil && time.Since(t.created) < ticketLifetime
}

var validKey = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// captchaImage downloads one captcha image. The server sometimes answers with
// an error page or an empty body, so the response is checked before it is used.
func (s *session) captchaImage(ctx context.Context, target, key string) ([]byte, error) {
	resp, e := s.do(ctx, target, selectURL, nil, true)
	if e != nil {
		return nil, fmt.Errorf("获取教务验证码图片失败 · %w", e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取教务验证码图片失败 · %s · HTTP %d", schoolStage(resp.Request), resp.StatusCode)
	}
	if _, err := captchaImageURL(resp.Request.URL.String(), key); err != nil {
		return nil, errors.New("教务验证码图片响应异常，请重新登录")
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "image/") {
		return nil, errors.New("教务验证码图片响应异常，请重新登录")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if e != nil || len(b) == 0 || len(b) >= 16<<20 {
		return nil, errors.New("教务验证码图片响应异常，请重新登录")
	}
	return b, nil
}

func (s *session) prepare(ctx context.Context, n int) (t ticket) {
	t.created = time.Now()
	parent := ctx
	ctx, cancel := context.WithDeadline(ctx, t.created.Add(ticketLifetime))
	defer cancel()
	defer func() {
		if parent.Err() != nil {
			t = ticket{err: parent.Err()}
			return
		}
		if ctx.Err() == context.DeadlineExceeded || time.Since(t.created) >= ticketLifetime {
			t = ticket{err: errTicketExpired}
		}
	}()
	// A bad captcha response is retried immediately with a fresh key.
	for range 3 {
		b, _, e := s.request(ctx, aa+"/captcha/refresh/", selectURL, nil)
		if e != nil {
			t.err = fmt.Errorf("刷新教务验证码失败 · %w", e)
			return
		}
		var obj struct {
			Key      string
			ImageURL string `json:"image_url"`
		}
		if json.Unmarshal(b, &obj) != nil || !validKey.MatchString(obj.Key) {
			t.err = errors.New("刷新教务验证码失败，未返回有效标识，请检查选课开放时间")
			return
		}
		target, err := captchaImageURL(obj.ImageURL, obj.Key)
		if err != nil {
			t.err = err
			return
		}
		img, err := s.captchaImage(ctx, target, obj.Key)
		if err != nil {
			t.err = err
			continue
		}
		t.key = obj.Key
		t.answer, t.err = s.solve(ctx, img, captchaCourse, n)
		return
	}
	return
}

var feedback = regexp.MustCompile(`message\s*\+=\s*"([^"]+?)<br\s*/?>"`)

func (s *session) submit(ctx context.Context, item course, t ticket) error {
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !t.usable() {
			t = s.prepare(ctx, 3)
		}
		if errors.Is(t.err, errTicketExpired) && attempt == 0 {
			s.report("验证码识别超时，重新申请一次")
			continue
		}
		if t.err != nil {
			return t.err
		}
		if !t.usable() {
			return errTicketExpired
		}
		form := url.Values{"checkboxs": {item.ID}, "hashkey": {t.key}, "answer": {t.answer}}
		ref := selectURL
		if item.Source == sourceCross {
			form.Set("is_cross", "true")
			ref = action + "load&iframe=cross"
		}
		_, _, e := s.request(ctx, action+"submit", ref, form)
		uncertain := errors.New("提交结果未知，请在教务系统核对后再操作")
		if e != nil {
			return uncertain
		}
		b, page, e := s.request(ctx, selectURL, selectURL, nil)
		if e != nil || !strings.HasPrefix(page, selectURL) {
			return uncertain
		}
		// The page can carry several messages; judging only the first one
		// misreads a result that follows a notice.
		found := feedback.FindAllSubmatch(b, -1)
		if len(found) == 0 {
			return uncertain
		}
		parts := make([]string, 0, len(found))
		for _, m := range found {
			parts = append(parts, string(m[1]))
		}
		message := strings.Join(parts, "\n")
		if strings.Contains(message, "验证码") && attempt == 0 {
			s.report("验证码被拒，换新验证码重试")
			t = ticket{}
			continue
		}
		if !strings.Contains(message, "成功") || strings.Contains(message, "不成功") || strings.Contains(message, "失败") {
			return errors.New(message)
		}
		s.report(item.Name + " · " + message)
		return nil
	}
	return errors.New("验证码未通过")
}
func (s *session) run(ctx context.Context, publish func([]course)) error {
	defer s.client.CloseIdleConnections()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if e := s.login(ctx); e != nil {
		return e
	}
	s.report("登录成功，开始监测 · " + s.keys)
	var pending chan ticket
	var prepared ticket
	sent := map[string]bool{}

	for {
		rows, e := s.list(ctx)
		if e != nil {
			return e
		}
		publish(rows)
		if len(rows) == 0 {
			s.report("暂未匹配课程，2 秒后刷新")
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
				continue
			}
		}
		if s.targets == nil {
			s.targets = identities(rows)
		}
		if pending != nil {
			select {
			case prepared = <-pending:
				pending = nil
				if prepared.err != nil && !errors.Is(prepared.err, errTicketExpired) {
					return prepared.err
				}
			default:
			}
		}
		if !s.confirmed(rows) {
			return errors.New("教学班信息变更或重复，请核对课程后重新开始")
		}
		p, e := makePlan(rows, sent)
		if e != nil {
			return e
		}
		waiting := p.waiting + p.blocked + len(p.candidates)
		for _, item := range p.candidates {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if item.Notice != "" {
				s.report("选课限制 · " + item.Notice)
			}
			s.report("正在处理 · " + item.Name + " / " + item.Teacher)
			if pending != nil {
				select {
				case prepared = <-pending:
					pending = nil
					if prepared.err != nil && !errors.Is(prepared.err, errTicketExpired) {
						return prepared.err
					}
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if prepared.usable() {
				s.report("使用预获取结果，已申请 " + time.Since(prepared.created).Round(time.Second).String())
			}
			if e = s.submit(ctx, item, prepared); e != nil {
				return e
			}
			prepared = ticket{}
			sent[item.group()] = true
		}
		if waiting == 0 {
			if p.closed > 0 {
				return errors.New("有课程显示选课完，已停止监测")
			}
			s.report("已选或同课程已有选班")
			return nil
		}
		if p.waiting > 0 && pending == nil && !prepared.usable() && !s.prefetchOff.Load() {
			prepared = ticket{}
			s.report("等待名额，预获取一张验证码，最多使用 55 秒")
			ch := make(chan ticket, 1)
			pending = ch
			go func() { ch <- s.prepare(ctx, 1) }()
		}
		s.report(fmt.Sprintf("监测中 · %d 门待确认，2 秒后刷新", waiting))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
func identity(r course) string { return r.Name + "\x00" + r.Teacher + "\x00" + r.Source }
func identities(rows []course) map[string]string {
	m := map[string]string{}
	for _, r := range rows {
		if r.Selected {
			continue
		}
		k := identity(r)
		if _, ok := m[k]; ok {
			return nil
		}
		m[k] = r.ID
	}
	return m
}

// Full rows can lack a checkbox. Bind the first ID only for a unique, confirmed class.
func (s *session) confirmed(rows []course) bool {
	current := identities(rows)
	if current == nil || s.targets == nil {
		return false
	}
	for k, id := range current {
		prev, ok := s.targets[k]
		if !ok || prev != "" && id != "" && prev != id {
			return false
		}
		if id != "" {
			s.targets[k] = id
		}
	}
	return true
}

// Resolve the URL exactly as the page does. Keep query parameters and
// restrict both the source and final image to the academic system.
func captchaImageURL(raw, key string) (string, error) {
	if raw == "" {
		return aa + "/captcha/image/" + key + "/", nil
	}
	base, _ := url.Parse(selectURL)
	u, err := base.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "aa.bjtu.edu.cn" || u.User != nil || u.Fragment != "" || !strings.HasPrefix(u.Path, "/captcha/image/") || !validKey.MatchString(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/captcha/image/"), "/")) {
		return "", errors.New("教务验证码图片地址异常")
	}
	return u.String(), nil
}
