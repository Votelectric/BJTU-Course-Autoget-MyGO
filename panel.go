package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type screen struct {
	active            *session
	prefetch          bool
	saved, vaultIssue bool
	settings
	win                                     *mygo.Window
	cancel, balanceCancel                   context.CancelFunc
	rows                                    []course
	events                                  []string
	status, balance, answer, elapsed, stage string
	manual                                  string
	picture                                 ui.ImageSource
	failed, offline                         bool
	generation, lookup                      int
}

func (v *screen) note(msg string) {
	v.status = msg
	v.events = append([]string{time.Now().Format("15:04:05") + "    " + msg}, v.events...)
	if len(v.events) > 60 {
		v.events = v.events[:60]
	}
}
func (o settings) validate() error {
	if o.kind < kindRequired || o.kind > kindAuto {
		return errors.New("请选择课程类型")
	}
	if strings.TrimSpace(o.keys) == "" {
		return errors.New("请填写选课列表")
	}
	for _, k := range strings.Split(normalizeKeys(o.keys), ",") {
		if strings.Contains(k, "#") && !sectionSpec.MatchString(strings.TrimSpace(k)) {
			return errors.New("指定班级请用课程号#班号，如 C112004B#08")
		}
		if strings.TrimSpace(k) == "" {
			return errors.New("选课列表中有空项，请检查逗号")
		}
	}
	if strings.TrimSpace(o.user) == "" || o.pass == "" {
		return errors.New("请填写 MIS 账户名和密码")
	}
	if o.ocrMode == ocrLLM {
		if strings.TrimSpace(o.baseURL) == "" || strings.TrimSpace(o.llmKey) == "" || strings.TrimSpace(o.llmModel) == "" {
			return errors.New("请填写大模型接口地址、密钥和模型名称")
		}
		_, err := llmEndpoint(o.baseURL)
		return err
	}
	if strings.TrimSpace(o.api) == "" || o.secret == "" {
		return errors.New("请填写图鉴账户名和密码")
	}
	return nil
}
func normalizeKeys(s string) string {
	return strings.NewReplacer("＃", "#", "，", ",", "、", ",", "\r\n", ",", "\n", ",").Replace(strings.TrimSpace(s))
}
func accountBalance(ctx context.Context, c *http.Client, user, pass string) string {
	q := url.Values{"username": {user}, "password": {pass}}
	r, _ := http.NewRequestWithContext(ctx, "GET", "https://api.ttshitu.com/queryAccountInfo.json?"+q.Encode(), nil)
	resp, e := c.Do(r)
	if e != nil {
		return ""
	}
	defer resp.Body.Close()
	var body struct {
		Success bool
		Data    struct{ Balance json.Number }
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&body) != nil || !body.Success {
		return ""
	}
	return body.Data.Balance.String()
}
func (v *screen) refreshBalance() {
	if v.balanceCancel != nil {
		v.balanceCancel()
	}
	v.lookup++
	id := v.lookup
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	v.balanceCancel = cancel
	user, pass := strings.TrimSpace(v.api), v.secret
	v.balance = "查询中"
	go func() {
		defer cancel()
		result := accountBalance(ctx, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, user, pass)
		v.win.Update(func() {
			if id != v.lookup {
				return
			}
			v.balanceCancel = nil
			if user != strings.TrimSpace(v.api) || pass != v.secret {
				v.balance = ""
				return
			}
			if result == "" {
				v.balance = "查询失败"
				return
			}
			v.balance = result
		})
	}()
}
func (v *screen) clear() {
	if v.balanceCancel != nil {
		v.balanceCancel()
	}
	*v = screen{win: v.win, prefetch: v.prefetch, saved: v.saved, vaultIssue: v.vaultIssue, settings: settings{kind: -1}, offline: v.offline, generation: v.generation + 1, lookup: v.lookup + 1}
}
func (v *screen) toggleService() {
	v.offline = !v.offline
	if v.offline {
		if v.cancel != nil {
			v.cancel()
		}
		if v.balanceCancel != nil {
			v.balanceCancel()
			v.lookup++
			v.balanceCancel = nil
			v.balance = ""
		}
		v.note("服务已停止")
	} else {
		v.note("服务已就绪")
	}
}
func (v *screen) start() {
	if v.cancel != nil || v.offline {
		return
	}
	if e := v.validate(); e != nil {
		v.note(e.Error())
		return
	}
	o := v.settings
	o.keys = normalizeKeys(o.keys)
	o.user = strings.TrimSpace(o.user)
	o.api = strings.TrimSpace(o.api)
	o.baseURL = strings.TrimSpace(o.baseURL)
	o.llmKey = strings.TrimSpace(o.llmKey)
	o.llmModel = strings.TrimSpace(o.llmModel)
	v.generation++
	id := v.generation
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	v.rows = nil
	v.picture = nil
	v.answer = ""
	v.stage = ""
	v.elapsed = ""
	v.failed = false
	v.note("正在登录统一身份认证")
	if v.ocrMode != ocrLLM {
		v.refreshBalance()
	}
	update := func(fn func()) {
		v.win.Update(func() {
			if v.generation == id && v.cancel != nil && !v.offline {
				fn()
			}
		})
	}
	s := newSession(o, func(msg string) { update(func() { v.note(msg) }) })
	v.active = s
	s.prefetchOff.Store(!v.prefetch)
	s.show = func(img []byte, kind int, result string, d time.Duration) {
		if ctx.Err() != nil {
			return
		}
		update(func() { v.showImage(img, kind, result, d) })
	}
	go func() {
		err := s.run(ctx, func(items []course) { update(func() { v.rows = items }) })
		stopped := ctx.Err() != nil
		cancel()
		v.win.Update(func() {
			if id != v.generation {
				return
			}
			v.cancel = nil
			v.active = nil

			switch {
			case v.offline:
				v.note("服务已停止")
			case stopped:
				v.note("任务已停止。如已发出提交，请核对教务记录")
			case err != nil:
				v.failed = true
				v.note(err.Error())
			default:
				v.note("任务结束 · 已选或同课程已有选班")
			}
		})
	}()
}
func (v *screen) showImage(img []byte, kind int, result string, d time.Duration) {
	v.stage = "选课验证码"
	if kind == captchaLogin {
		v.stage = "登录验证码"
	}
	v.picture = nil
	if len(img) > 0 && len(img) < 2<<20 {
		v.picture, _ = ui.DecodeImage(img)
	}
	v.answer = result
	v.elapsed = ""
	if d > 0 {
		v.elapsed = fmt.Sprintf("%d ms", d.Milliseconds())
	}
}
// sendManual hands a typed answer to the running task. Recognition waits for
// it only while a captcha is being solved, so a stale answer is dropped.
func (v *screen) sendManual() {
	answer := strings.TrimSpace(v.manual)
	if v.active == nil || answer == "" {
		return
	}
	v.manual = ""
	select {
	case v.active.manual <- answer:
		v.note("已提交手动验证码")
	default:
		v.note("当前没有等待输入的验证码")
	}
}

func (v *screen) recognition(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(10).Background(t.Surface).Padding(14).Radius(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			if v.ocrMode == ocrLLM {
				ui.Text(c, "大模型识图").Bold()
				ui.Text(c, strings.TrimSpace(v.llmModel)).TextColor(t.Accent)
			} else {
				ui.Text(c, "图鉴余额").Bold()
				balance := v.balance
				if balance == "" {
					balance = "—"
				}
				ui.Text(c, balance).TextColor(t.Accent)
			}
			ui.Spacer(c)
			if ui.Checkbox(c.Key("prefetch"), &v.prefetch, "预获取（55 秒）").Changed() && v.active != nil {
				v.active.prefetchOff.Store(!v.prefetch)
				if v.prefetch {
					v.note("已启用预获取")
				} else {
					v.note("已停止后台续取，已有验证码可用至过期")
				}
			}
			if v.ocrMode != ocrLLM {
				if ui.Button(c.Key("balance"), "获取余额").Disabled(v.offline || v.balanceCancel != nil || strings.TrimSpace(v.api) == "" || v.secret == "").Clicked() {
					v.refreshBalance()
				}
			}
		})
		ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Width(198).Height(78).Background(t.Background).Radius(8).Center().Children(func() {
				if v.picture == nil {
					msg := "等待验证码"
					if v.stage != "" {
						msg = "图片无法显示"
					}
					ui.Text(c, msg).TextColor(t.TextMuted)
				} else {
					ui.Image(c, v.picture).Width(188).Height(70)
				}
			})
			ui.Column(c).Grow(1).Gap(6).Children(func() {
				stage := v.stage
				if stage == "" {
					stage = "验证码"
				}
				ui.Text(c, stage).Bold()
				result, elapsed := v.answer, v.elapsed
				if result == "" {
					result = "—"
				}
				if elapsed == "" {
					elapsed = "—"
				}
				ui.Text(c, "识别结果    "+result)
				ui.Text(c, "识别耗时    "+elapsed).TextColor(t.TextMuted)
			})
		})
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c.Key("manual"), &v.manual).Placeholder("自动识别失败时在此输入验证码").FillWidth().Height(34).Disabled(v.active == nil)
			if ui.Button(c.Key("manual-send"), "提交").Height(34).Disabled(v.active == nil || strings.TrimSpace(v.manual) == "").Clicked() {
				v.sendManual()
			}
		})
	})
}
