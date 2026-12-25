package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestHandoffChoosesRedirectForm(t *testing.T) {
	s := newSession(settings{}, func(string) {})
	s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == module {
			return reply(r, `<form action="https://aa.bjtu.edu.cn/secondary/"></form><form id="redirect" method="GET" action="https://aa.bjtu.edu.cn/entry/?stale=private"></form>`), nil
		}
		if r.URL.RequestURI() != "/entry/?" {
			t.Error("did not select the empty GET redirect form")
		}
		return reply(r, "ok"), nil
	})
	if e := s.link(context.Background()); e != nil {
		t.Fatal(e)
	}
}

func TestForbiddenSummary(t *testing.T) {
	for _, tc := range []struct{ body, category string }{
		{"<h1>403 Forbidden</h1>", "未说明"},
		{"<h1>Forbidden</h1>CSRF verification failed. Request aborted.", "CSRF"},
		{"<main>登录状态已失效，请重新登录。</main>", "登录状态"},
		{"<div>请在校园网内访问</div>", "校园网"},
		{"<p>无权访问该模块</p>", "权限"},
		{"<p>请求过于频繁</p>", "频率"},
		{"<script>const hint='请求过于频繁'</script><h1>Forbidden</h1>", "未说明"},
		{"", "空响应"},
	} {
		var log []string
		s := newSession(settings{}, func(msg string) { log = append(log, msg) })
		s.diagnostic = true
		s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			body := tc.body
			if body != "" {
				body += "<span>private</span>"
			}
			res := reply(r, body)
			res.StatusCode = 403
			res.Header.Set("Set-Cookie", "private")
			return res, nil
		})
		_, _, e := s.request(context.Background(), aa+"/entry/private?token=private", misOrigin, nil)
		if e == nil {
			t.Fatal("expected 403")
		}
		output := strings.Join(log, " ") + e.Error()
		if strings.Contains(output, "private") || !strings.Contains(output, tc.category) {
			t.Errorf("missing category %s or privacy failure", tc.category)
		}
	}
}
func TestHandoffRefusesUnknownForms(t *testing.T) {
	for _, form := range []string{
		`<form id="redirect" method="POST" action="https://aa.bjtu.edu.cn/entry/"></form>`,
		`<form id="redirect" action="https://aa.bjtu.edu.cn/entry/"><input name="unexpected"></form>`,
		`<form id="redirect" action="https://aa.bjtu.edu.cn.example.net/"></form>`,
		`<form id="redirect" action="http://aa.bjtu.edu.cn/"></form>`,
		`<form id="redirect" action="https://aa.bjtu.edu.cn/"></form><form id="redirect" action="https://aa.bjtu.edu.cn/"></form>`,
	} {
		s := newSession(settings{}, func(string) {})
		s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != module {
				t.Fatal("unexpected follow-up request")
			}
			return reply(r, form), nil
		})
		if err := s.link(context.Background()); err == nil {
			t.Fatal("accepted unfamiliar redirect")
		}
	}
}

// Exercise the actual Go HTTP encoders against a local TLS server. The test
// rewrites only the destination to loopback and uses fictional path data.
func TestHandoffWire(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprintf("HTTP%d", version), func(t *testing.T) {
			local := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.ProtoMajor != version || r.Method != "GET" {
					t.Error("unexpected protocol or method")
				}
				switch r.Host {
				case "mis.bjtu.edu.cn":
					if r.RequestURI != "/module/module/10/" {
						t.Error("unexpected module path")
					}
					io.WriteString(w, `<form id="redirect" method="get" action="https://aa.bjtu.edu.cn/entry/synthetic/"></form>`)
				case "aa.bjtu.edu.cn":
					if r.Referer() != misOrigin {
						t.Error("wrong AA referrer")
					}
					switch r.RequestURI {
					case "/entry/synthetic/?":
						switch r.UserAgent() {
						case "Go-http-client/1.1", "Go-http-client/2.0":
							t.Log("local UA:", r.UserAgent())
						case "":
							t.Log("empty UA")
						default:
							t.Log("custom UA")
						}
						http.SetCookie(w, &http.Cookie{Name: "test_session", Value: "demo", Path: "/", Secure: true})
						http.Redirect(w, r, "/notice/item/", http.StatusFound)
					case "/notice/item/":
						if _, err := r.Cookie("test_session"); err != nil {
							t.Error("session not retained after redirect")
						}
						io.WriteString(w, "ok")
					default:
						t.Error("unexpected request target")
						w.WriteHeader(400)
					}
				default:
					t.Error("unexpected destination")
					w.WriteHeader(400)
				}
			}))
			local.EnableHTTP2 = version == 2
			local.StartTLS()
			defer local.Close()
			addr, _ := url.Parse(local.URL)
			s := newSession(settings{}, func(string) {})
			c := local.Client()
			s.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
				copy := req.Clone(req.Context())
				copy.Host = req.URL.Host
				copy.URL.Host = addr.Host
				res, err := c.Transport.RoundTrip(copy)
				if res != nil {
					res.Request = req
				}
				return res, err
			})
			if err := s.link(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAAChallengeIsNotSuccessfulLogin(t *testing.T) {
	for _, direct := range []bool{true, false} {
		calls := 0
		s := newSession(settings{}, func(string) {})
		s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			res := reply(r, "")
			switch r.URL.String() {
			case module:
				if !direct {
					return reply(r, `<form action="https://aa.bjtu.edu.cn/entry/" id="redirect"></form>`), nil
				}
			case aa + "/entry/?":
			case aa + "/client/login/?next=private":
				return reply(r, "login"), nil
			default:
				t.Fatal("unexpected stage")
			}
			res.StatusCode = 302
			res.Header.Set("Location", aa+"/client/login/?next=private")
			return res, nil
		})
		err := s.link(context.Background())
		if err == nil || !strings.Contains(err.Error(), "登录页") || strings.Contains(err.Error(), "private") {
			t.Errorf("AA login page not identified (%d requests)", calls)
		}
	}
}
