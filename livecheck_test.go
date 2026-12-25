//go:build livecheck

package main

import (
	"context"
	"encoding/json"
	"github.com/zalando/go-keyring"
	"testing"
	"time"
)

// Run explicitly only with the account owner's authorization.
func TestLiveMISOnce(t *testing.T) {
	raw, err := keyring.Get(vaultService, vaultAccount)
	var a struct{ MIS, Password string }
	if err != nil || json.Unmarshal([]byte(raw), &a) != nil || a.MIS == "" || a.Password == "" {
		t.Fatal("未取得已保存的 MIS 凭据")
	}
	s := newSession(settings{user: a.MIS, pass: a.Password, kind: 0}, func(msg string) { t.Log(msg) })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := s.diagnose(ctx); err != nil {
		t.Fatal(err)
	}
}
