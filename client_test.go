package main

import (
	"context"
	"github.com/egoist/mygo/ui"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(r *http.Request, body string) *http.Response {
	return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

func TestValidation(t *testing.T) {
	for _, o := range []settings{{}, {user: "demo", pass: "test", keys: " ，,"}, {user: "demo", pass: "test", keys: "英语"}} {
		if o.validate() == nil {
			t.Fatal("invalid input accepted")
		}
	}
	for _, s := range []string{"http://aa.bjtu.edu.cn/", "https://mis.bjtu.edu.cn.example.org", "https://aa.bjtu.edu.cn:9000", "https://user@aa.bjtu.edu.cn"} {
		u, _ := url.Parse(s)
		if allowed(u) {
			t.Fatal(s)
		}
	}
	if _, err := loginFields([]byte("<form></form>"), settings{}); err == nil {
		t.Fatal("invalid form accepted")
	}
}
func TestCourseTable(t *testing.T) {
	for kind := range 2 {
		prefix := "<table></table>"
		extra := ""
		if kind == 1 {
			prefix = ""
			extra = "<td></td>"
		}
		data := prefix + `<table><tr><td><input name="checkboxs" type="checkbox" value="87"></td>` + extra + `<td>英语</td><td>2</td><td></td><td></td>`
		if kind == 0 {
			data += "<td></td>"
		}
		data += "<td>张老师</td></tr></table>"
		o := settings{kind: kind, keys: "物理，英语"}
		rows, err := o.parse([]byte(data))
		if err != nil || len(rows) != 1 || !rows[0].Available || rows[0].Teacher != "张老师" {
			t.Fatal(rows, err)
		}
		if o.matches("高级英语") {
			t.Fatal("advanced matched")
		}
		if _, err = o.parse(nil); err == nil {
			t.Fatal("missing table")
		}
	}
}
func TestRaceAndRetry(t *testing.T) {
	s := newSession(settings{}, func(string) {})
	var calls atomic.Int32
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) <= 3 {
			return reply(r, "invalid"), nil
		}
		return reply(r, `{"success":true,"data":{"result":"test"}}`), nil
	})
	v, e := s.solve(context.Background(), []byte("mock"), 16, 3)
	if e != nil || v != "test" || calls.Load() > 6 {
		t.Fatal(e, calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = s.solve(ctx, nil, 3, 1); e == nil {
		t.Fatal("cancel ignored")
	}
}
func TestSubmission(t *testing.T) {
	s := newSession(settings{}, func(string) {})
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return reply(r, `{"success":true,"data":{"result":"test"}}`), nil
	})
	posts := 0
	s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case action + "submit":
			posts++
			return reply(r, ""), nil
		case selectURL:
			if posts == 1 {
				return reply(r, `message += "验证码错误<br/>";`), nil
			}
			return reply(r, `message += "选课成功<br/>";`), nil
		case aa + "/captcha/refresh/":
			return reply(r, `{"key":"mock"}`), nil
		case aa + "/captcha/image/mock/":
			return reply(r, "image"), nil
		}
		t.Fatal("unexpected endpoint")
		return nil, nil
	})
	e := s.submit(context.Background(), course{ID: "123"}, ticket{key: "mock1", answer: "test", created: time.Now()})
	if e != nil || posts != 2 {
		t.Fatal(posts, e)
	}
}
func TestWindow(t *testing.T) {
	for _, v := range []*screen{{}, {rows: []course{{Name: "大学英语", Teacher: "张老师", Seats: "2", Available: true}}}} {
		img := ui.Render(v.view, 970, 740, 1)
		if img == nil {
			t.Fatal("render failed")
		}
		if len(v.rows) > 0 {
			f, e := os.CreateTemp(t.TempDir(), "course-preview-*.png")
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
			t.Log(f.Name())
		}
	}
}
func TestLoginAndQuery(t *testing.T) {
	s := newSession(settings{user: "sample", pass: "example", keys: "英语"}, func(string) {})
	logged := false
	s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case home:
			if logged {
				return reply(r, "home"), nil
			}
			res := reply(r, "")
			res.StatusCode = 302
			res.Header.Set("Location", sso+"/o/authorize/")
			return res, nil
		case sso + "/o/authorize/":
			return reply(r, `<form id="loginForm"><input name="flowId" value="123"><input name="username"><input name="password"></form>`), nil
		case sso + "/sso/login":
			if r.FormValue("flowId") != "123" || r.FormValue("username") != "sample" {
				t.Fatal("form")
			}
			logged = true
			res := reply(r, "")
			res.StatusCode = 302
			res.Header.Set("Location", home)
			return res, nil
		case module:
			return reply(r, `<form action="https://aa.bjtu.edu.cn/"></form>`), nil
		case aa + "/?":
			return reply(r, "ok"), nil
		case selectURL:
			return reply(r, "<table></table><table><tr><td>已选</td><td>英语</td><td>0</td><td></td><td></td><td></td><td>张老师</td></tr></table>"), nil
		}
		t.Fatal("unexpected request")
		return nil, nil
	})
	var got []course
	if err := s.run(context.Background(), func(rows []course) { got = rows }); err != nil || len(got) != 1 || !got[0].Selected {
		t.Fatal(got, err)
	}
}
