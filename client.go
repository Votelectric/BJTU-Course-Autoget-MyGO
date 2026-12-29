package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emmansun/gmsm/sm2"
	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

const (
	home      = "https://mis.bjtu.edu.cn/home/"
	misOrigin = "https://mis.bjtu.edu.cn/"
	module    = "https://mis.bjtu.edu.cn/module/module/10/"
	aa        = "https://aa.bjtu.edu.cn"
	sso       = "https://sso.bjtu.edu.cn"
	selectURL = aa + "/course_selection/courseselecttask/selects/"
	action    = aa + "/course_selection/courseselecttask/selects_action/?action="
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:162.0) Gecko/20100101 Firefox/162.0"
)

// Course types offered on the selection page.
const (
	kindRequired = 0
	kindElective = 1
	kindRestudy  = 2
	kindCross    = 3
	kindAuto     = 4
)

// Where a row came from. Cross-grade rows need an extra flag on submit.
const (
	sourceRequired = "required"
	sourceRestudy  = "restudy"
	sourceCross    = "cross"
	sourceElective = "elective"
)

// tableSpec describes how one course table is laid out.
type tableSpec struct {
	source            string
	table             int
	restudy           bool
	nameCol, seatsCol int
	notice            bool
}

var specs = map[int]tableSpec{
	kindRequired: {source: sourceRequired, table: 1, nameCol: 1, seatsCol: 2, notice: true},
	kindRestudy:  {source: sourceRestudy, table: 2, restudy: true, nameCol: 1, seatsCol: 2, notice: true},
	kindElective: {source: sourceElective, table: 0, nameCol: 2, seatsCol: 3},
	kindCross:    {source: sourceCross, table: 0, nameCol: 2, seatsCol: 3},
}

type settings struct {
	user, pass, api, secret, keys string
	baseURL, llmKey, llmModel     string
	advanced                      bool
	kind                          int
	// ocrMode selects the captcha recognizer: 0 keeps the paid provider, 1 uses
	// an OpenAI-compatible vision model supplied by the user.
	ocrMode int
}
type session struct {
	diagnostic  bool
	prefetchOff atomic.Bool
	settings
	client  *http.Client
	ocr     *http.Client
	report  func(string)
	targets map[string]string
	// manual carries an answer typed by the operator while recognition runs.
	manual       chan string
	crossRetryAt time.Time

	show func([]byte, int, string, time.Duration)
}

func allowed(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return false
	}
	switch u.Hostname() {
	case "mis.bjtu.edu.cn", "aa.bjtu.edu.cn", "sso.bjtu.edu.cn":
		return true
	}
	return false
}
func newSession(o settings, report func(string)) *session {
	jar, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	return &session{settings: o, client: &http.Client{Transport: schoolTransport(), Jar: jar, Timeout: 30 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 10 || !allowed(r.URL) || r.Method != "GET" {
			return errors.New("跳转异常")
		}
		return nil
	}}, ocr: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, report: report, manual: make(chan string, 1)}
}

// do issues one school request. follow=false keeps the first response so the
// caller can tell a stage that is not open from a normal page.
func (s *session) do(ctx context.Context, target, ref string, form url.Values, follow bool) (*http.Response, error) {
	method := "GET"
	var body io.Reader
	if form != nil {
		method = "POST"
		body = strings.NewReader(form.Encode())
	}
	r, e := http.NewRequestWithContext(ctx, method, target, body)
	if e != nil || !allowed(r.URL) {
		return nil, errors.New("学校服务地址异常")
	}
	r.Header.Set("User-Agent", userAgent)
	if ref != "" {
		r.Header.Set("Referer", ref)
	}
	if form != nil {
		r.Header.Set("Origin", "https://"+r.URL.Host)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if target == aa+"/captcha/refresh/" || target == action+"submit" || strings.HasPrefix(target, sso+"/api/captcha/") {
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	c := *s.client
	if ref == misOrigin && strings.HasPrefix(target, aa+"/") {
		check := c.CheckRedirect
		c.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if check != nil {
				if err := check(next, via); err != nil {
					return err
				}
			}
			// Preserve the browser origin on the AA redirect, not the entry ticket URL.
			if next.URL.Host == "aa.bjtu.edu.cn" {
				next.Header.Set("Referer", misOrigin)
			}
			return nil
		}
	}
	if !follow {
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	resp, e := c.Do(r)
	if e != nil {
		return nil, errors.New("无法连接学校服务，请检查网络或校园网访问权限")
	}
	return resp, nil
}

func (s *session) request(ctx context.Context, target, ref string, form url.Values) ([]byte, string, error) {
	submit := target == action+"submit"
	resp, e := s.do(ctx, target, ref, form, !submit)
	if e != nil {
		return nil, "", e
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden && s.diagnostic {
		s.report(forbiddenSummary(resp))
	}
	if resp.StatusCode >= 400 || resp.StatusCode >= 300 && !submit {
		return nil, "", fmt.Errorf("%s失败 · %s · HTTP %d", schoolStage(resp.Request), resp.Request.Method, resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if e != nil || len(b) >= 16<<20 {
		return nil, "", fmt.Errorf("%s · 响应不完整", schoolStage(resp.Request))
	}
	return b, resp.Request.URL.String(), nil
}

func attr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k {
			return a.Val
		}
	}
	return ""
}
func tags(n *html.Node, t string) (out []*html.Node) {
	for a := range n.Descendants() {
		if a.Type == html.ElementNode && a.Data == t {
			out = append(out, a)
		}
	}
	return
}
func byID(n *html.Node, id string) *html.Node {
	for a := range n.Descendants() {
		if a.Type == html.ElementNode && attr(a, "id") == id {
			return a
		}
	}
	return nil
}
func content(n *html.Node) string {
	var b strings.Builder
	for a := range n.Descendants() {
		if a.Type == html.TextNode {
			b.WriteString(a.Data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

var smConfig = regexp.MustCompile(`"sm2"\s*:\s*(\{[^{}]*\})`)
var needCode = regexp.MustCompile(`"(?:code)"\s*:\s*"?411\d\d|"captchaType"\s*:\s*(?:"[^"]+"|[1-9])`)

func loginFields(b []byte, o settings) (url.Values, error) {
	doc, _ := html.Parse(bytes.NewReader(b))
	v := url.Values{}
	for _, f := range tags(doc, "form") {
		if attr(f, "id") == "loginForm" {
			for _, i := range tags(f, "input") {
				if k := attr(i, "name"); k != "" && attr(i, "type") != "checkbox" {
					v.Set(k, attr(i, "value"))
				}
			}
			break
		}
	}
	if v.Get("flowId") == "" || !v.Has("username") || !v.Has("password") {
		return nil, errors.New("无法解析统一认证表单")
	}
	pwd := o.pass
	if m := smConfig.FindSubmatch(b); m != nil {
		var cfg struct {
			Enabled   bool
			PublicKey string
		}
		if json.Unmarshal(m[1], &cfg) != nil {
			return nil, errors.New("认证配置异常")
		}
		if cfg.Enabled {
			key, _ := base64.StdEncoding.DecodeString(cfg.PublicKey)
			pub, e := sm2.NewPublicKey(key)
			if e != nil {
				return nil, errors.New("认证公钥异常")
			}
			enc, e := sm2.Encrypt(rand.Reader, pub, []byte(pwd), sm2.NewPlainEncrypterOpts(sm2.MarshalUncompressed, sm2.C1C3C2))
			if e != nil {
				return nil, errors.New("密码加密失败")
			}
			pwd = base64.StdEncoding.EncodeToString(enc[1:])
		}
	} else if bytes.Contains(b, []byte(`"sm2"`)) {
		return nil, errors.New("无法解析加密配置")
	}
	v.Set("username", o.user)
	v.Set("password", pwd)
	v.Set("loginType", "username_password")
	v.Set("captcha", "")
	return v, nil
}
func (s *session) login(ctx context.Context) error {
	need := false
	for attempt := 0; attempt < 3; attempt++ {
		b, page, e := s.request(ctx, home, "", nil)
		if e != nil {
			return e
		}
		if strings.HasPrefix(page, home) {
			return s.link(ctx)
		}
		if !strings.HasPrefix(page, sso+"/o/authorize/") {
			return errors.New("未进入统一认证页面")
		}
		v, e := loginFields(b, s.settings)
		if e != nil {
			return e
		}
		if need || needCode.Match(b) {
			if s.diagnostic {
				return errors.New("SSO 要求登录验证码，诊断已停止，未调用识别服务")
			}
			if miss := s.ocrMissing(); miss != "" {
				return errors.New("登录需要验证码，" + miss)
			}
			s.report("正在识别登录验证码")
			data, _, e := s.request(ctx, sso+"/api/captcha/getCaptcha?rnd="+strconv.FormatInt(time.Now().UnixMilli(), 10), page, url.Values{})
			if e != nil {
				return e
			}
			var x struct {
				Data struct{ CaptchaID, CaptchaImg string }
			}
			if json.Unmarshal(data, &x) != nil || x.Data.CaptchaID == "" {
				return errors.New("登录验证码异常")
			}
			img := x.Data.CaptchaImg
			img = img[strings.LastIndex(img, ",")+1:]
			raw, e := base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(img), "="))
			if e != nil || len(raw) == 0 {
				return errors.New("验证码图片异常")
			}
			ans, e := s.solve(ctx, raw, captchaLogin, 1)
			if e != nil {
				return e
			}
			val, _ := json.Marshal(map[string]string{"captchaId": x.Data.CaptchaID, "captchaValue": ans})
			v.Set("captcha", string(val))
		}
		b, page, e = s.request(ctx, sso+"/sso/login", page, v)
		if e != nil {
			return e
		}
		if strings.HasPrefix(page, home) {
			return s.link(ctx)
		}
		if needCode.Match(b) {
			need = true
			continue
		}
		if !bytes.Contains(b, []byte("loginForm")) {
			_, page, e = s.request(ctx, home, "", nil)
			if e != nil {
				return e
			}
			if strings.HasPrefix(page, home) {
				return s.link(ctx)
			}
		}
		return errors.New("统一认证失败，请检查账号、密码或额外验证要求")
	}
	return errors.New("登录验证码未通过")
}
func (s *session) link(ctx context.Context) error {
	b, page, e := s.request(ctx, module, home, nil)
	if e != nil {
		return e
	}
	if strings.HasPrefix(page, aa+"/") {
		return validateLanding(page)
	}
	d, _ := html.Parse(bytes.NewReader(b))
	target, label, err := handoffTarget(d)
	if err != nil {
		return err
	}
	if s.diagnostic {
		s.report(label)
	}
	_, page, e = s.request(ctx, target, misOrigin, nil)
	if e != nil {
		return e
	}
	return validateLanding(page)
}

type course struct {
	ID, Name, Teacher, Seats  string
	Code, Notice, Source      string
	Closed, OtherSelected     bool
	Available, Selected, Full bool
}

func (o settings) matches(name string) bool {
	text := strings.Join(strings.Fields(name), "")
	for _, key := range strings.Split(normalizeKeys(o.keys), ",") {
		key = strings.Join(strings.Fields(key), "")
		if key == "" || strings.Contains(key, "#") || (!o.advanced && strings.Contains(name, "高级") && !strings.Contains(key, "高级")) {
			continue
		}
		_, rest, ok := strings.Cut(text, key)
		if !ok {
			continue
		}
		last := key[len(key)-1]
		if last >= '0' && last <= '9' && len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
			continue
		}
		return true
	}
	return false
}

// parse resolves the table that matches the selected course type.
func (o settings) parse(b []byte) ([]course, error) {
	spec, ok := specs[o.kind]
	if !ok {
		return nil, errors.New("请选择课程类型")
	}
	return o.parseTable(b, spec)
}

func (o settings) parseTable(b []byte, spec tableSpec) ([]course, error) {
	d, _ := html.Parse(bytes.NewReader(b))
	var table *html.Node
	if spec.restudy {
		if holder := byID(d, "restudy"); holder != nil {
			if found := tags(holder, "table"); len(found) > 0 {
				table = found[0]
			}
		}
	}
	if table == nil {
		tables := tags(d, "table")
		if len(tables) <= spec.table {
			return nil, errors.New("未找到课程表，请检查选课开放时间或重新登录")
		}
		table = tables[spec.table]
	}
	var out []course
	selected := map[string]bool{}
	notices := map[string]string{}
	for node := range d.Descendants() {
		if id := attr(node, "id"); strings.HasSuffix(id, "_notice") {
			notices[strings.TrimSuffix(id, "_notice")] = content(node)
		}
	}
	for _, row := range tags(table, "tr") {
		cells := tags(row, "td")
		if len(cells) < 7 {
			continue
		}
		name := content(cells[spec.nameCol])
		status := strings.TrimSpace(content(cells[0]))
		item := course{Name: name, Teacher: content(cells[6]), Seats: content(cells[spec.seatsCol]), Source: spec.source, Selected: strings.Contains(status, "已选"), Full: strings.Contains(status, "无余量"), Closed: strings.Contains(status, "选课完")}
		if m := coursePrefix.FindStringSubmatch(name); m != nil {
			item.Code = strings.ToUpper(m[1])
		}
		if spec.notice && len(cells) > 8 {
			item.Notice = content(cells[8])
		}
		var box *html.Node
		for _, i := range tags(cells[0], "input") {
			if !strings.EqualFold(attr(i, "type"), "checkbox") || attr(i, "name") != "checkboxs" {
				continue
			}
			if box != nil {
				box = nil
				break
			}
			box = i
		}
		if box != nil {
			code := strings.ToUpper(strings.TrimSpace(attr(box, "kch")))
			if item.Code == "" {
				item.Code = code
			}
			id := strings.TrimSpace(attr(box, "value"))
			if enabledCheckbox(box) && validClassID.MatchString(id) && (code == "" || code == item.Code) {
				item.ID = id
				if text := notices[id]; text != "" {
					item.Notice = text
				}
				item.Available = !item.Selected && !item.Full && !item.Closed
			}
		}
		if item.Selected && item.Code != "" {
			selected[item.Code] = true
		}
		if o.matchesClass(item) {
			out = append(out, item)
		}
	}
	for i := range out {
		r := &out[i]
		if !r.Selected && selected[r.Code] {
			r.Available = false
			r.OtherSelected = true
		}
	}
	return out, nil
}

func iframeURL(source string) string {
	return action + "load&iframe=" + source + "&page=1&perpage=1000"
}

// iframe reads an elective or cross-grade table. The school redirects these to
// the required-course page while the stage is closed, so redirects are not
// followed: a redirect means the stage is not open, not that rows are missing.
func (s *session) iframe(ctx context.Context, source string) ([]byte, error) {
	label := "任选课"
	if source == sourceCross {
		label = "跨年级选课"
	}
	resp, e := s.do(ctx, iframeURL(source), aa+"/notice/item/", nil, false)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		target := ""
		if loc, err := url.Parse(resp.Header.Get("Location")); err == nil {
			abs := resp.Request.URL.ResolveReference(loc)
			target = abs.Host + abs.Path
			if strings.TrimSuffix(abs.String(), "/") == strings.TrimSuffix(selectURL, "/") {
				return nil, fmt.Errorf("当前阶段未开放%s：教务系统将%s请求重定向到必修/限选选课页，请等待%s开放后再重试", label, label, label)
			}
			lower := strings.ToLower(abs.Path)
			if strings.Contains(lower, "/login") || strings.Contains(lower, "/sso") || strings.Contains(lower, "/auth") {
				return nil, errors.New("登录会话已失效，请重新登录后再试")
			}
		}
		return nil, fmt.Errorf("%s页面被重定向到 %s，当前阶段可能未开放%s", label, target, label)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%s失败 · %s · HTTP %d", schoolStage(resp.Request), resp.Request.Method, resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if e != nil || len(b) >= 16<<20 {
		return nil, fmt.Errorf("%s · 响应不完整", schoolStage(resp.Request))
	}
	return b, nil
}

func (s *session) list(ctx context.Context) ([]course, error) {
	if s.kind == kindAuto {
		return s.listAuto(ctx)
	}
	spec, ok := specs[s.kind]
	if !ok {
		return nil, errors.New("请选择课程类型")
	}
	if spec.source == sourceElective || spec.source == sourceCross {
		b, e := s.iframe(ctx, spec.source)
		if e != nil {
			return nil, e
		}
		return s.parseTable(b, spec)
	}
	b, page, e := s.request(ctx, selectURL, aa+"/notice/item/", nil)
	if e != nil {
		return nil, e
	}
	if !strings.HasPrefix(page, aa+"/course_selection/") {
		return nil, errors.New("教务会话失效或尚未开放")
	}
	return s.parseTable(b, spec)
}

// listAuto merges the required, restudy and cross-grade tables. A closed
// cross-grade stage is retried once a minute instead of every poll.
func (s *session) listAuto(ctx context.Context) ([]course, error) {
	b, page, e := s.request(ctx, selectURL, aa+"/notice/item/", nil)
	if e != nil {
		return nil, e
	}
	if !strings.HasPrefix(page, aa+"/course_selection/") {
		return nil, errors.New("教务会话失效或尚未开放")
	}
	out, err := s.parseTable(b, specs[kindRequired])
	if err != nil {
		return nil, err
	}
	if rows, err := s.parseTable(b, specs[kindRestudy]); err == nil {
		out = append(out, rows...)
	}
	if now := time.Now(); now.After(s.crossRetryAt) {
		cross, err := s.iframe(ctx, sourceCross)
		switch {
		case err != nil && strings.Contains(err.Error(), "会话已失效"):
			return nil, err
		case err != nil && strings.Contains(err.Error(), "未开放跨年级选课"):
			s.crossRetryAt = now.Add(time.Minute)
		case err != nil:
			s.report("自动模式拉取跨年级课表失败 · " + err.Error())
		default:
			if rows, err := s.parseTable(cross, specs[kindCross]); err == nil {
				out = append(out, rows...)
			}
		}
	}
	return dedupe(out), nil
}

// dedupe drops rows repeated across tables so one class is never submitted twice.
func dedupe(rows []course) []course {
	seen := map[string]bool{}
	out := make([]course, 0, len(rows))
	for _, r := range rows {
		key := r.ID
		if key == "" {
			key = identity(r) + "\x00" + r.Source
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func enabledCheckbox(i *html.Node) bool {
	for n := i; n != nil; n = n.Parent {
		for _, a := range n.Attr {
			switch a.Key {
			case "disabled", "hidden", "inert":
				return false
			case "aria-disabled":
				if strings.EqualFold(a.Val, "true") {
					return false
				}
			case "style":
				style := strings.Join(strings.Fields(strings.ToLower(a.Val)), "")
				if strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden") {
					return false
				}
			}
		}
	}
	return true
}
func (r course) statusLabel() string {
	if r.Selected {
		return "已选"
	}
	if r.OtherSelected {
		return "同课已选"
	}
	if r.Closed {
		return "选课完"
	}
	if r.Full {
		return "无余量"
	}
	if !r.Available {
		return "不可选"
	}
	if n, e := strconv.Atoi(r.Seats); e == nil && n > 0 {
		return "可选 · 余量 " + r.Seats
	}
	return "可选"
}

var coursePrefix = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*[:：]`)
var validClassID = regexp.MustCompile(`^[1-9][0-9]*$`)

var sectionSpec = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*#\s*([0-9]{1,3})$`)
var sectionToken = regexp.MustCompile(`\s+([0-9]{1,3})(?:$|\s|班|[\p{Han}])`)

// An explicit course#section narrows even a broad keyword for the same course.
func (o settings) matchesClass(r course) bool {
	if r.Code == "" {
		return o.matches(r.Name)
	}
	explicit, byCode := false, false
	for _, key := range strings.Split(normalizeKeys(o.keys), ",") {
		key = strings.TrimSpace(key)
		if strings.EqualFold(key, r.Code) {
			byCode = true
		}
		m := sectionSpec.FindStringSubmatch(key)
		if m == nil || !strings.EqualFold(m[1], r.Code) {
			continue
		}
		explicit = true
		parts := sectionToken.FindAllStringSubmatch(r.Name, -1)
		if len(parts) == 1 && parts[0][1] == m[2] {
			return true
		}
	}
	return !explicit && (byCode || o.matches(r.Name))
}
