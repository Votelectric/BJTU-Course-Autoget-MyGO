package main

import (
	"bytes"
	"context"
	"errors"
	"github.com/egoist/mygo/ui"
	"image/png"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestPanel(t *testing.T) {
	v := &screen{settings: settings{kind: -1, user: "demo", pass: "demo", api: "demo", secret: "demo", keys: "网球07, C102009B"}}
	if v.validate() == nil {
		t.Fatal("course type required")
	}
	v.kind = 1
	if v.validate() != nil || !v.matches("网球 07") || !v.matches("C102009B:英语") {
		t.Fatal("course matching")
	}
	v.keys = "网球,,英语"
	if v.validate() == nil {
		t.Fatal("empty term")
	}
	v.keys = "网球07"
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Query().Get("username") != "demo" {
			t.Fatal("balance request")
		}
		return reply(r, `{"success":true,"data":{"balance":"12.35"}}`), nil
	})}
	v.balance = accountBalance(context.Background(), client, "demo", "demo")
	if v.balance != "12.35" {
		t.Fatal("balance")
	}
	var b bytes.Buffer
	if e := png.Encode(&b, ui.Render(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.Hex("#eef6ff")).Center().Children(func() { ui.Text(c, "示例图片").Bold().FontSize(24) })
	}, 180, 66, 1)); e != nil {
		t.Fatal(e)
	}
	v.showImage(b.Bytes(), 16, "示例图片", 1780*time.Millisecond)
	if v.picture == nil || v.elapsed != "1780 ms" || v.answer != "示例图片" {
		t.Fatal("image")
	}
	v.rows = []course{{Name: "网球 07", Teacher: "示例教师", Full: true}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v.cancel = cancel
	v.note("监测中 · 1 门待确认，0.5 秒后刷新")
	img := ui.Render(v.view, 970, 800, 1)
	if path := os.Getenv("COURSE_PREVIEW"); path != "" {
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if e = png.Encode(f, img); e != nil {
			t.Fatal(e)
		}
	}
	v.toggleService()
	if ctx.Err() == nil || !v.offline {
		t.Fatal("service stop")
	}
	v.cancel = nil
	v.toggleService()
	v.clear()
	if v.offline || v.kind != -1 || v.picture != nil || v.pass != "" {
		t.Fatal("clear")
	}
}

func TestSingleStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s := newSession(settings{keys: "网球07"}, func(string) {})
	var logins, queries, posts, images int
	s.show = func(img []byte, kind int, result string, d time.Duration) { images++ }
	s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return reply(r, `{"success":true,"data":{"result":"demo"}}`), nil
	})
	s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case home:
			logins++
			return reply(r, "ok"), nil
		case module:
			return reply(r, `<form action="https://aa.bjtu.edu.cn/"></form>`), nil
		case aa + "/?":
			return reply(r, "ok"), nil
		case selectURL:
			queries++
			if queries == 1 {
				return reply(r, "<table></table><table></table>"), nil
			}
			if queries == 3 {
				return reply(r, `message += "选课成功<br/>";`), nil
			}
			cell := "已选"
			if queries == 2 {
				cell = `<input name="checkboxs" type="checkbox" value="7">`
			}
			return reply(r, "<table></table><table><tr><td>"+cell+"</td><td>网球 07</td><td>***</td><td></td><td></td><td></td><td>教师</td><td></td><td>限制说明</td></tr></table>"), nil
		case aa + "/captcha/refresh/":
			return reply(r, `{"key":"mock","image_url":"/captcha/image/mock/"}`), nil
		case aa + "/captcha/image/mock/":
			return reply(r, "image"), nil
		case action + "submit":
			posts++
			return reply(r, ""), nil
		}
		t.Fatal("unexpected request")
		return nil, nil
	})
	if e := s.run(ctx, func([]course) {}); e != nil || logins != 1 || posts != 1 || queries != 4 || images != 2 {
		t.Fatal(e, logins, posts, queries, images)
	}
}

func TestSessionLossError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s := newSession(settings{keys: "英语"}, func(string) {})
	var logins, queries int
	s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case home:
			logins++
			return reply(r, "ok"), nil
		case module:
			return reply(r, `<form action="https://aa.bjtu.edu.cn/"></form>`), nil
		case aa + "/?":
			return reply(r, "ok"), nil
		case selectURL:
			queries++
			if queries == 1 {
				res := reply(r, "")
				res.StatusCode = 302
				res.Header.Set("Location", aa+"/client/login/")
				return res, nil
			}
			return reply(r, "<table></table><table><tr><td>已选</td><td>英语</td><td>0</td><td></td><td></td><td></td><td>张老师</td></tr></table>"), nil
		case aa + "/client/login/":
			return reply(r, "login"), nil
		}
		t.Fatal("unexpected request", r.URL.String())
		return nil, nil
	})
	if e := s.run(ctx, func([]course) {}); !errors.Is(e, errSessionLost) || logins != 1 || queries != 1 {
		t.Fatal(e, logins, queries)
	}
}
