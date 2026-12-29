package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo/ui"
	"net/http"
	"strings"
)

// Use only fixed labels; authentication URLs may contain session data.
func schoolStage(r *http.Request) string {
	p := r.URL.Path
	switch r.URL.Hostname() {
	case "mis.bjtu.edu.cn":
		if p == "/home/" {
			return "MIS 首页"
		}
		if p == "/module/module/10/" {
			return "MIS 教务模块"
		}
		return "MIS 认证回跳"
	case "sso.bjtu.edu.cn":
		if p == "/sso/login" && r.Method == "POST" {
			return "SSO 登录提交"
		}
		if strings.HasPrefix(p, "/api/captcha/") {
			return "SSO 登录验证码"
		}
		return "SSO 认证页面"
	case "aa.bjtu.edu.cn":
		switch p {
		case "/course_selection/courseselecttask/selects/":
			return "AA 必修课列表"
		case "/course_selection/courseselecttask/selects_action/":
			switch r.URL.Query().Get("action") {
			case "load":
				return "AA 任选课列表"
			case "submit":
				return "AA 选课提交"
			}
		case "/captcha/refresh/":
			return "AA 验证码刷新"
		}
		if strings.HasPrefix(p, "/captcha/image/") {
			return "AA 验证码图片"
		}
		return "AA 教务平台"
	}
	return "学校服务"
}

type stageTransport struct {
	base   http.RoundTripper
	report func(string)
}

func (t stageTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		t.report(schoolStage(r) + " · 连接失败")
	} else if resp.StatusCode < 400 {
		t.report(fmt.Sprintf("%s · %s · HTTP %d", schoolStage(r), r.Method, resp.StatusCode))
	}
	return resp, err
}

func (s *session) diagnose(ctx context.Context) error {
	defer s.client.CloseIdleConnections()
	base := s.client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	s.client.Transport = stageTransport{base, s.report}
	s.diagnostic = true
	if err := s.login(ctx); err != nil {
		return err
	}
	s.report("登录成功，正在检查课程列表")
	_, err := s.list(ctx)
	return err
}
func (v *screen) diagnosticView(c *ui.Context) {
	busy := v.cancel != nil
	ui.Column(c).Fill().Padding(24).Gap(14).Children(func() {
		ui.Text(c, "登录诊断").Bold().FontSize(22)
		ui.Text(c, "仅登录并查询一次课程列表，不提交选课，不调用识别服务。").TextColor(c.Theme().TextMuted)
		ui.Row(c).Gap(14).Disabled(busy).Children(func() {
			ui.Radio(c.Key("required"), &v.kind, kindRequired, "必修课")
			ui.Radio(c.Key("restudy"), &v.kind, kindRestudy, "重修")
			ui.Radio(c.Key("cross"), &v.kind, kindCross, "跨年级")
			ui.Radio(c.Key("elective"), &v.kind, kindElective, "任选课")
		})
		ui.TextInput(c.Key("mis"), &v.user).Placeholder("MIS 账户名").FillWidth().Height(36).Disabled(busy)
		ui.TextInput(c.Key("pass"), &v.pass).Password().Placeholder("MIS 密码").FillWidth().Height(36).Disabled(busy)
		if busy {
			if ui.Button(c.Key("stop"), "停止诊断").Clicked() {
				v.cancel()
			}
		} else if ui.PrimaryButton(c.Key("run"), "开始诊断").Disabled(strings.TrimSpace(v.user) == "" || v.pass == "").Clicked() {
			v.startDiagnostic()
		}
		ui.Text(c, "诊断记录 · 最新在上").Bold()
		ui.Scroll(c).Grow(1).FillWidth().Background(c.Theme().Surface).Padding(16).Gap(10).Children(func() {
			for i, msg := range v.events {
				el := ui.Text(c, msg).FillWidth()
				if i == 0 && v.failed {
					el.TextColor(c.Theme().Danger)
				}
			}
		})
	})
}
func (v *screen) startDiagnostic() {
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	v.failed = false
	v.events = nil
	v.note("开始检查 MIS 和统一身份认证")
	s := newSession(settings{user: strings.TrimSpace(v.user), pass: v.pass, kind: v.kind}, func(msg string) { v.win.Update(func() { v.note(msg) }) })
	go func() {
		err := s.diagnose(ctx)
		stopped := errors.Is(ctx.Err(), context.Canceled)
		cancel()
		v.win.Update(func() {
			v.cancel = nil
			if stopped {
				v.note("已停止诊断")
			} else if err != nil {
				v.failed = true
				v.note(err.Error())
			} else {
				v.note("诊断完成 · 登录和课程列表正常")
			}
		})
	}()
}
