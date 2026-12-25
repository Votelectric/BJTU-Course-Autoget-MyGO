package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestBrowserCaptcha(t *testing.T) {
	for _, tc := range []struct{ stage, body, want string }{
		{"refresh", `{"key":"mock","image_url":"/captcha/image/mock/"}`, "/captcha/image/mock/"},
		{"image", `{"key":"mock","image_url":"/captcha/image/mock/?version=2"}`, "/captcha/image/mock/?version=2"},
		{"absolute", `{"key":"mock","image_url":"https://aa.bjtu.edu.cn/captcha/image/mock/"}`, "/captcha/image/mock/"},
		{"fallback", `{"key":"mock"}`, "/captcha/image/mock/"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			s := newSession(settings{}, func(string) {})
			s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
				return reply(r, `{"success":true,"data":{"result":"demo"}}`), nil
			})
			s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || r.Referer() != selectURL {
					t.Fatal("wrong method or referer")
				}
				if r.URL.Path == "/captcha/refresh/" {
					if tc.stage != "refresh" || r.Header.Get("X-Requested-With") == "XMLHttpRequest" {
						return reply(r, tc.body), nil
					}
				} else if r.URL.RequestURI() == tc.want && r.Header.Get("X-Requested-With") == "" {
					return reply(r, "image"), nil
				}
				res := reply(r, "not found")
				res.StatusCode = 404
				return res, nil
			})
			got := s.prepare(context.Background(), 1)
			if got.err != nil || got.answer != "demo" {
				t.Fatalf("prepare: %v", got.err)
			}
		})
	}
}
func TestCaptchaStageErrors(t *testing.T) {
	for _, stage := range []string{"刷新教务验证码", "获取教务验证码图片"} {
		s := newSession(settings{}, func(string) {})
		s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/captcha/refresh/" && stage == "获取教务验证码图片" {
				return reply(r, `{"key":"mock"}`), nil
			}
			res := reply(r, "")
			res.StatusCode = 404
			return res, nil
		})
		got := s.prepare(context.Background(), 1)
		if got.err == nil || !strings.Contains(got.err.Error(), stage) || !strings.Contains(got.err.Error(), "404") {
			t.Fatal(got.err)
		}
	}
}
func TestUnsafeImageURL(t *testing.T) {
	for _, raw := range []string{"//example.org/captcha/image/mock/", "http://aa.bjtu.edu.cn/captcha/image/mock/", "/captcha/image/../admin", "/home/", "https://mis.bjtu.edu.cn/captcha/image/mock/", "/captcha/image/mock%2Fother/"} {
		if _, err := captchaImageURL(raw, "mock"); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
