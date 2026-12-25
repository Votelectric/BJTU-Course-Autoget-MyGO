package main

import "errors"

func (r course) group() string {
	if r.Code != "" {
		return r.Code
	}
	return identity(r)
}

type plan struct {
	candidates []course

	waiting, closed, blocked int
}

// Keep page order and submit only the first available section per course code.
func makePlan(rows []course, sent map[string]bool) (plan, error) {
	var p plan
	groups := map[string][]course{}
	selected := map[string]bool{}
	ids := map[string]bool{}
	var order []string
	for _, r := range rows {
		k := r.group()
		if r.Selected || r.OtherSelected {
			selected[k] = true
		}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], r)
		if r.Available {
			if r.ID == "" || ids[r.ID] {
				return plan{}, errors.New("教学班编号缺失或重复，已停止提交")
			}
			ids[r.ID] = true
		}
	}
	for _, k := range order {
		if selected[k] {
			continue
		}
		if sent[k] {
			return plan{}, errors.New("已提交，课程表尚未确认，请到教务系统核对")
		}
		var available []course
		full, blocked := false, false
		for _, r := range groups[k] {
			switch {
			case r.Closed:
				continue
			case r.Full:
				full = true
			case r.Available:
				available = append(available, r)
			default:
				blocked = true
			}
		}
		if len(available) == 0 {
			switch {
			case full:
				p.waiting++
			case blocked:
				p.blocked++
			default:
				p.closed++
			}
			continue
		}
		p.candidates = append(p.candidates, available[0])
	}
	return p, nil
}
