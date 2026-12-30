package main

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestTicketAge(t *testing.T) {
	for _, age := range []time.Duration{54 * time.Second, 55 * time.Second, 61 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			s := newSession(settings{}, func(string) {})
			s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
				return reply(r, `{"success":true,"data":{"result":"fresh"}}`), nil
			})
			var submitted string
			s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case aa + "/captcha/refresh/":
					return reply(r, `{"key":"new"}`), nil
				case aa + "/captcha/image/new/":
					return reply(r, "image"), nil
				case action + "submit":
					submitted = r.FormValue("hashkey")
					return reply(r, ""), nil
				case selectURL:
					return reply(r, `message += "选课成功<br/>";`), nil
				}
				t.Fatal("unexpected request")
				return nil, nil
			})
			old := ticket{created: time.Now(), key: "old", answer: "demo"}
			time.Sleep(age)
			err := s.submit(context.Background(), course{ID: "123"}, old)
			want := "old"
			if age >= 55*time.Second {
				want = "new"
			}
			if err != nil || submitted != want {
				t.Errorf("%v submitted %s, want %s: %v", age, submitted, want, err)
			}
		})
	}
}
func TestSlowRecognitionExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSession(settings{}, func(string) {})
		s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/captcha/refresh/" {
				return reply(r, `{"key":"mock"}`), nil
			}
			if r.URL.Path == "/captcha/image/mock/" {
				return reply(r, "image"), nil
			}
			t.Fatal("unexpected submission")
			return nil, nil
		})
		s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
		start := time.Now()
		got := s.prepare(context.Background(), 1)
		if got.err != errTicketExpired || got.usable() || time.Since(start) != 55*time.Second {
			t.Fatal("late result accepted", got.err)
		}
	})
}
func TestMonitorRenewal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := newSession(settings{keys: "高级综合英语08"}, func(string) {})
		var requests []time.Time
		s.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
			case home:
				return reply(r, "ok"), nil
			case module:
				return reply(r, `<form action="https://aa.bjtu.edu.cn/"></form>`), nil
			case aa + "/?":
				return reply(r, "ok"), nil
			case selectURL:
				return reply(r, string(table(classRow("无余量", "08", "")))), nil
			case aa + "/captcha/refresh/":
				requests = append(requests, time.Now())
				return reply(r, `{"key":"mock"}`), nil
			case aa + "/captcha/image/mock/":
				return reply(r, "image"), nil
			}
			t.Error("unexpected request")
			return nil, context.Canceled
		})
		s.ocr.Transport = transport(func(r *http.Request) (*http.Response, error) {
			select {
			case <-time.After(10 * time.Second):
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return reply(r, `{"success":true,"data":{"result":"demo"}}`), nil
		})
		done := make(chan error, 1)
		go func() { done <- s.run(ctx, func([]course) {}) }()
		time.Sleep(60 * time.Second)
		synctest.Wait()
		s.prefetchOff.Store(true)
		time.Sleep(70 * time.Second)
		synctest.Wait()
		if len(requests) != 2 || requests[1].Sub(requests[0]) < ticketLifetime || requests[1].Sub(requests[0]) >= ticketLifetime+pollInterval {
			t.Fatal("unexpected renewal", requests)
		}
		s.prefetchOff.Store(false)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if len(requests) != 3 {
			t.Fatal("resume failed")
		}
		cancel()
		if err := <-done; err != context.Canceled {
			t.Fatal(err)
		}
	})
}
