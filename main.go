package main

import (
	"flag"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"log"
)

func (v *screen) view(c *ui.Context) {
	t := c.Theme()
	busy := v.cancel != nil
	muted := func(s string) { ui.Text(c, s).FontSize(13).TextColor(t.TextMuted) }
	title := func(s string) { ui.Text(c, s).Bold().FontSize(16) }
	field := func(k, label string, p *string, secret bool) {
		el := ui.TextInput(c.Key(k), p).Label(label).Placeholder(label).FillWidth().Height(34)
		if secret {
			el.Password()
		}
	}
	ui.Column(c).Fill().Background(t.Background).Padding(22).Gap(16).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Column(c).Background(ui.Hex("#14665C")).Radius(10).Width(44).Height(44).Center().Children(func() { ui.Text(c, "交").FontSize(23).Bold().TextColor(ui.Hex("#FFFFFF")) })
			ui.Column(c).Gap(3).Children(func() { ui.Text(c, "选课助手").Bold().FontSize(22); muted("北京交通大学   /   本科教务") })
			ui.Spacer(c)
			if v.offline {
				muted("服务已停止")
			} else {
				muted("服务已就绪")
			}
			if ui.Button(c.Key("clear"), "清空本次信息").Disabled(busy).Clicked() {
				v.clear()
			}
		})
		ui.Row(c).FillWidth().Grow(1).Gap(18).Children(func() {
			ui.Column(c).Width(318).FillHeight().Background(t.Surface).Radius(14).Padding(18).Gap(12).Children(func() {
				ui.Scroll(c).Grow(1).FillWidth().Gap(8).Disabled(busy).Children(func() {
					title("课程类型")
					ui.Row(c).Gap(16).Children(func() {
						ui.Radio(c.Key("required"), &v.kind, kindRequired, "必修课")
						ui.Radio(c.Key("restudy"), &v.kind, kindRestudy, "重修")
						ui.Radio(c.Key("cross"), &v.kind, kindCross, "跨年级")
					})
					ui.Row(c).Gap(16).Children(func() {
						ui.Radio(c.Key("elective"), &v.kind, kindElective, "任选课")
						ui.Radio(c.Key("auto"), &v.kind, kindAuto, "自动")
					})
					muted("自动模式会合并必修、重修和跨年级课表。")
					title("统一身份认证")
					field("user", "MIS 账户名", &v.user, false)
					field("pass", "MIS 密码", &v.pass, true)
					title("验证码识别")
					ui.Row(c).Gap(22).Children(func() {
						ui.Radio(c.Key("ocr-provider"), &v.ocrMode, ocrProvider, "图鉴识别")
						ui.Radio(c.Key("ocr-llm"), &v.ocrMode, ocrLLM, "大模型识图")
					})
					if v.ocrMode == ocrLLM {
						field("baseurl", "Base URL", &v.baseURL, false)
						field("llmkey", "API Key", &v.llmKey, true)
						field("llmmodel", "模型名称", &v.llmModel, false)
					} else {
						field("api", "图鉴 API 账户名", &v.api, false)
						field("secret", "图鉴 API 密码", &v.secret, true)
					}
					v.vaultControls(c)
					title("选课列表")
					ui.TextArea(c.Key("keys"), &v.keys).Label("选课列表").Placeholder("网球07, C112004B#08").Height(60).FillWidth()
					muted("指定班级用课程号#班号，保留前导零。多个目标用逗号分隔。")
					ui.Checkbox(c.Key("advanced"), &v.advanced, "是否抢高级课")
				})
				ui.Text(c, "同一账号只开一个客户端。开始后自动识别验证码并提交首个匹配班。").FontSize(13).TextColor(t.Warning).FillWidth()
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					if busy {
						if ui.Button(c.Key("stop"), "停止").Grow(1).Height(36).Clicked() {
							v.cancel()
							v.note("正在停止任务")
						}
					} else if ui.PrimaryButton(c.Key("start"), "开始").Grow(1).Height(36).Disabled(v.offline || v.validate() != nil).Clicked() {
						v.start()
					}
					label := "停止服务"
					if v.offline {
						label = "启动服务"
					}
					if ui.Button(c.Key("service"), label).Height(36).Clicked() {
						v.toggleService()
					}
				})
			})
			ui.Column(c).Grow(1).FillHeight().Gap(12).Children(func() {
				v.recognition(c)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					title(fmt.Sprintf("匹配课程   %d", len(v.rows)))
					ui.Spacer(c)
					muted("按课程名或课程号匹配")
				})
				ui.Scroll(c).FillWidth().Grow(1).Background(t.Surface).Radius(12).Padding(14).Gap(10).Children(func() {
					if len(v.rows) == 0 {
						ui.Column(c).FillWidth().PaddingY(14).Center().Gap(9).Children(func() { title("暂无课程"); muted("填写选课列表后点击「开始」。") })
					}
					for _, r := range v.rows {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).PaddingY(5).Children(func() {
							ui.Column(c).Grow(1).Gap(4).Children(func() { ui.Text(c, r.Name).Bold(); muted(r.Teacher + "    " + r.ID) })
							label, color := r.statusLabel(), t.TextMuted
							if r.Selected {
								color = t.Accent
							} else if r.Available {
								color = t.Success
							}
							ui.Text(c, label).TextColor(color).Bold()
						})
					}
				})
				title("任务记录")
				ui.Scroll(c).FillWidth().Height(130).Background(t.Surface).Radius(12).Padding(12).Gap(7).Children(func() {
					if len(v.events) == 0 {
						muted("尚未开始任务")
					}
					for _, msg := range v.events {
						muted(msg)
					}
				})
			})
		})
		color := t.TextMuted
		if v.failed {
			color = t.Danger
		} else if busy {
			color = t.Accent
		}
		msg := v.status
		if !busy && !v.offline && !v.failed {
			if err := v.validate(); err != nil {
				msg = err.Error()
			}
		}
		if msg == "" {
			msg = "就绪    ·    自动选课未启动"
		}
		ui.Text(c, msg).TextColor(color).FontSize(13).MaxLines(2)
	})
}

var launchMode string

func main() {
	diagnose := flag.Bool("diagnose", launchMode == "diagnose", "仅检查登录和课程列表")
	flag.Parse()
	v := &screen{prefetch: true, settings: settings{kind: -1}}
	mygo.App.SetName("BJTU Course")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		if v.win != nil {
			if v.win.IsMinimized() {
				v.win.Restore()
			}
			v.win.Focus()
		}
	})
	v.restoreAccounts()
	mygo.App.WhenReady(func() {
		if *diagnose {
			v.kind = 0
			v.win = mygo.NewWindow(mygo.WindowOptions{Title: "北京交通大学选课助手 · 登录诊断", Width: 660, Height: 690, MinWidth: 520, MinHeight: 500, Content: ui.View(v.diagnosticView)})
			return
		}
		v.win = mygo.NewWindow(mygo.WindowOptions{Title: "北京交通大学选课助手", Width: 970, Height: 800, MinWidth: 840, MinHeight: 700, Content: ui.View(v.view)})
	})
	if e := mygo.App.Run(); e != nil {
		log.Fatal(e)
	}
}
