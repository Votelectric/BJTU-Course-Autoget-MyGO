package main

import (
	"errors"
	"github.com/zalando/go-keyring"
	"strings"
	"testing"
)

func TestLocalAccounts(t *testing.T) {
	keyring.MockInit()
	v := screen{settings: settings{kind: 1, user: "student", pass: "demo-mis", api: "provider", secret: "demo-api", keys: "private-course"}}
	v.saveAccounts()
	raw, e := keyring.Get(vaultService, vaultAccount)
	if e != nil || !v.saved || strings.Contains(raw, "private-course") {
		t.Fatal("unexpected vault record")
	}
	v.clear()
	if !v.saved || v.pass != "" || v.secret != "" {
		t.Fatal("clear session")
	}
	w := screen{settings: settings{kind: -1}}
	w.restoreAccounts()
	if !w.saved || !w.accounts().complete() || w.pass != "demo-mis" || w.secret != "demo-api" || w.keys != "" || w.kind != -1 || w.cancel != nil {
		t.Fatal("restore")
	}
	w.secret = "updated"
	w.saveAccounts()
	v.restoreAccounts()
	if v.secret != "updated" {
		t.Fatal("update")
	}
	w.forgetAccounts()
	if w.saved || w.user != "" || w.secret != "" {
		t.Fatal("forget")
	}
	if _, e = keyring.Get(vaultService, vaultAccount); !errors.Is(e, keyring.ErrNotFound) {
		t.Fatal("record retained")
	}
}
func TestVaultErrors(t *testing.T) {
	keyring.MockInitWithError(errors.New("private-detail"))
	defer keyring.MockInit()
	v := screen{settings: settings{user: "student", pass: "demo-mis", api: "provider", secret: "demo-api"}}
	v.restoreAccounts()
	v.saveAccounts()
	v.forgetAccounts()
	if v.saved || !v.vaultIssue {
		t.Fatal("failure not reported")
	}
	for _, msg := range v.events {
		if strings.Contains(msg, "private-detail") || strings.Contains(msg, "demo-") {
			t.Fatal("leaked credentials")
		}
	}
}
