package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestForbiddenStage(t *testing.T) {
	for _, tc := range []struct{ target, redirect, stage string }{
		{home, "", "MIS 首页"}, {home, sso + "/o/authorize/?ticket=private", "SSO 认证页面"},
		{sso + "/sso/login", "", "SSO 登录提交"}, {sso + "/api/captcha/getCaptcha?rnd=private", "", "SSO 登录验证码"},
		{module, "", "MIS 教务模块"}, {module, aa + "/entry/?code=private", "AA 教务平台"},
		{selectURL, "", "必修课列表"}, {action + "load&iframe=school", "", "任选课列表"},
	} {
		s := newSession(settings{}, func(msg string) {
			if strings.Contains(msg, "private") {
				t.Fatal("log leaked")
			}
		})
		s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			res := reply(r, "private")
			res.StatusCode = 403
			if tc.redirect != "" && r.URL.String() == tc.target {
				res.StatusCode = 302
				res.Header.Set("Location", tc.redirect)
			}
			return res, nil
		})
		var v url.Values
		if tc.target == sso+"/sso/login" {
			v = url.Values{"password": {"private"}}
		}
		_, _, err := s.request(context.Background(), tc.target, "", v)
		if err == nil || !strings.Contains(err.Error(), tc.stage) || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: %v", tc.stage, err)
		}
	}
}
func TestReadOnlyDiagnosis(t *testing.T) {
	var log []string
	s := newSession(settings{}, func(msg string) { log = append(log, msg) })
	s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			t.Fatal("unexpected POST")
		}
		switch r.URL.String() {
		case home:
			return reply(r, "home"), nil
		case module:
			return reply(r, `<form action="https://aa.bjtu.edu.cn/?code=private"></form>`), nil
		case aa + "/?":
			return reply(r, "ok"), nil
		case selectURL:
			return reply(r, "<table></table><table></table>"), nil
		}
		t.Fatal("unexpected request")
		return nil, nil
	})
	if e := s.diagnose(context.Background()); e != nil || len(log) < 4 || strings.Contains(strings.Join(log, ""), "private") {
		t.Fatal("diagnosis failed", e)
	}
}
func TestMISBrowserRedirect(t *testing.T) {
	for _, suffix := range []string{"", "?", "?id=demo"} {
		t.Run("query"+suffix, func(t *testing.T) {
			s := newSession(settings{}, func(string) {})
			landed := false
			s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
				res := reply(r, "")
				if r.URL.String() == module {
					return reply(r, `<form id="redirect" method="get" action="https://aa.bjtu.edu.cn/entry/`+suffix+`"></form>`), nil
				}
				if r.Referer() != "https://mis.bjtu.edu.cn/" || r.Method != "GET" {
					t.Error("unexpected referer or method")
					res.StatusCode = 403
				}
				switch r.URL.Path {
				case "/entry/":
					want := "?"
					if r.URL.RequestURI() != "/entry/"+want {
						t.Error("wrong query")
						res.StatusCode = 403
					}
					if res.StatusCode == 200 {
						res.StatusCode = 302
						res.Header.Set("Location", "/notice/item/")
					}
				case "/notice/item/":
					landed = true
				default:
					t.Fatal("unexpected redirect")
				}
				return res, nil
			})
			if err := s.link(context.Background()); err != nil || !landed {
				t.Fatal("AA handoff failed", err)
			}
		})
	}
}
