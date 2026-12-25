package main

import "testing"

func TestHiddenSeats(t *testing.T) {
	for _, tc := range []struct {
		cell, seats string
		want        bool
	}{
		{`<input name="checkboxs" type="checkbox" value="8">`, "***", true},
		{`<input type="hidden" value="token"><input name="checkboxs" type="CHECKBOX" value="8">`, "****", true},
		{`<input name="checkboxs" type="checkbox" value="8" disabled>`, "***", false},
		{`<input name="checkboxs" type="checkbox" value="8" aria-disabled="true">`, "3", false},
		{`<input name="checkboxs" type="checkbox" value="8" hidden>`, "***", false},
		{`<input type="text" value="8">`, "3", false},
		{`<input name="checkboxs" type="checkbox">`, "***", false},
		{"已选", "***", false}, {"无余量", "***", false},
	} {
		rows, e := (settings{keys: "高级综合英语"}).parse([]byte("<table></table><table><tr><td>" + tc.cell + "</td><td>C112004B:高级综合英语 08</td><td>" + tc.seats + "</td><td></td><td></td><td></td><td>教师</td></tr></table>"))
		if e != nil || len(rows) != 1 || rows[0].Available != tc.want {
			t.Errorf("%s => %+v %v", tc.cell, rows, e)
		}
	}
}
func TestSeatTransition(t *testing.T) {
	row := course{Name: "C112004B:高级综合英语 08", Teacher: "教师", Full: true}
	s := session{targets: identities([]course{row})}
	row.Full = false
	row.Available = true
	row.ID = "8"
	row.Seats = "***"
	if !s.confirmed([]course{row}) || row.statusLabel() != "可选" {
		t.Fatal("seat opening missed")
	}
	if s.confirmed([]course{row, row}) {
		t.Fatal("ambiguous rows accepted")
	}
	row.ID = "9"
	if s.confirmed([]course{row}) {
		t.Fatal("changed id accepted")
	}
	row.Name = "C112004B:高级综合英语 09"
	if s.confirmed([]course{row}) {
		t.Fatal("changed class accepted")
	}
}
