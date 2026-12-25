package main

import "testing"

func table(rows string) []byte { return []byte("<table></table><table>" + rows + "</table>") }
func classRow(cell, section, notice string) string {
	return "<tr><td>" + cell + "</td><td>C112004B:高级综合英语 " + section + " 语传学院</td><td>***</td><td>3</td><td>限选</td><td></td><td>教师</td><td></td><td>" + notice + "</td></tr>"
}

const box08 = `<label><input name="checkboxs" type="checkbox" class="ace checkbox" kch="C112004B" value="167981"><span class="lbl"></span></label>`
const box09 = `<input name="checkboxs" type="checkbox" kch="C112004B" value="167984">`

func TestSchoolMarkup(t *testing.T) {
	for _, tc := range []struct{ cell, want string }{
		{box08, "可选"}, {"选课完", "选课完"}, {"选课完" + box08, "选课完"},
		{`<input name="other" type="checkbox" value="123">`, "不可选"},
		{`<input name="checkboxs" type="checkbox" value="123" kch="C112003B">`, "不可选"},
		{box08 + box09, "不可选"},
	} {
		rows, e := (settings{keys: "高级综合英语08"}).parse(table(classRow(tc.cell, "08", "")))
		if e != nil || len(rows) != 1 || rows[0].statusLabel() != tc.want {
			t.Errorf("%s want %s, got %+v %v", tc.cell, tc.want, rows, e)
		}
	}
}
func TestOtherSectionSelected(t *testing.T) {
	rows, e := (settings{keys: "高级综合英语08"}).parse(table(classRow(box08, "08", "") + classRow("已选", "09", "")))
	if e != nil || len(rows) != 1 || rows[0].Available {
		t.Fatal(rows, e)
	}
}
func TestPinnedSection(t *testing.T) {
	for _, keys := range []string{"C112004B#08", "高级综合英语08", "C112004B#08,高级综合英语", "c112004b＃08"} {
		o := settings{keys: keys}
		rows, e := o.parse(table(classRow("无余量", "08", "") + classRow(box09, "09", "") + classRow(box09, "080", "")))
		if e != nil || len(rows) != 1 || !rows[0].Full {
			t.Fatal(keys, rows, e)
		}
		rows, e = o.parse(table(classRow(box08, "08", "限制说明") + classRow(box09, "09", "")))
		if e != nil || len(rows) != 1 || rows[0].ID != "167981" {
			t.Fatal(keys, rows, e)
		}
		p, e := makePlan(rows, nil)
		if e != nil || len(p.candidates) != 1 || p.candidates[0].ID != "167981" {
			t.Fatal(p, e)
		}
	}
	for _, bad := range []string{"C112004B#", "#08", "C112004B#08x"} {
		if (settings{keys: bad, user: "demo", pass: "demo", api: "demo", secret: "demo"}).validate() == nil {
			t.Fatal(bad)
		}
	}
}
func TestMutualExclusion(t *testing.T) {
	rows, e := (settings{keys: "C112004B"}).parse(table(classRow(box08, "08", "") + classRow(box09, "09", "")))
	if e != nil || len(rows) != 2 {
		t.Fatal(rows, e)
	}
	p, e := makePlan(rows, nil)
	if e != nil || len(p.candidates) != 1 || p.candidates[0].ID != "167981" {
		t.Fatal(p, e)
	}
	if _, e = makePlan(rows, map[string]bool{"C112004B": true}); e == nil {
		t.Fatal("repeat")
	}
	rows[0].Available = false
	rows[0].Full = true
	rows[1].Notice = "限制说明"
	p, e = makePlan(rows, nil)
	if e != nil || len(p.candidates) != 1 || p.candidates[0].ID != "167984" {
		t.Fatal(p, e)
	}
}
