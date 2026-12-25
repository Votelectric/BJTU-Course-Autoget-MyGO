package main

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/zalando/go-keyring"
)

const vaultService = "local.course.bjtu.credentials.v1"
const vaultAccount = "current-user"

// The system vault holds one record, so both accounts change together.
// Do not serialize settings: keywords, UI flags and session data stay in memory.
type accounts struct{ MIS, Password, Provider, Secret string }

func (v *screen) accounts() accounts {
	return accounts{strings.TrimSpace(v.user), v.pass, strings.TrimSpace(v.api), v.secret}
}
func (a accounts) complete() bool {
	return strings.TrimSpace(a.MIS) != "" && a.Password != "" && strings.TrimSpace(a.Provider) != "" && a.Secret != ""
}
func (v *screen) restoreAccounts() {
	raw, e := keyring.Get(vaultService, vaultAccount)
	if errors.Is(e, keyring.ErrNotFound) {
		return
	}
	var a accounts
	if e != nil || json.Unmarshal([]byte(raw), &a) != nil || !a.complete() {
		v.note("无法读取系统凭据，请手动填写。")
		v.vaultIssue = true
		return
	}
	v.user, v.pass, v.api, v.secret = a.MIS, a.Password, a.Provider, a.Secret
	v.saved = true
	v.note("已从系统凭据库填入 MIS 和图鉴账号密码")
}
func (v *screen) saveAccounts() {
	a := v.accounts()
	if !a.complete() {
		v.note("请先填写两组账号密码")
		return
	}
	data, e := json.Marshal(a)
	if e != nil || keyring.Set(vaultService, vaultAccount, string(data)) != nil {
		v.note("保存失败，请检查系统凭据库权限。未写入本地配置文件。")
		return
	}
	v.saved = true
	v.vaultIssue = false
	v.note("两组账号密码已保存，下次打开自动填入")
}
func (v *screen) forgetAccounts() {
	e := keyring.Delete(vaultService, vaultAccount)
	if e != nil && !errors.Is(e, keyring.ErrNotFound) {
		v.note("无法移除已保存的账号密码，请检查系统凭据库权限")
		return
	}
	v.saved = false
	v.vaultIssue = false
	v.user, v.pass, v.api, v.secret = "", "", "", ""
	v.balance = ""
	v.lookup++
	if v.balanceCancel != nil {
		v.balanceCancel()
		v.balanceCancel = nil
	}
	v.note("已从系统凭据库移除本应用保存的两组账号密码")
}
func (v *screen) vaultControls(c *ui.Context) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		label := "记住本机账号和密码"
		if v.saved {
			label = "更新已存账号密码"
		}
		if ui.Button(c.Key("save-login"), label).Grow(1).Disabled(!v.accounts().complete()).Clicked() {
			v.saveAccounts()
		}
		if v.saved || v.vaultIssue {
			if ui.Button(c.Key("forget-login"), "忘记账号").Clicked() {
				v.forgetAccounts()
			}
		}
	})
}
