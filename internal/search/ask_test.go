package search

import (
	"strings"
	"testing"
)

const (
	lease = "RESIDENTIAL LEASE AGREEMENT This agreement is made between the Landlord and the Tenant on July 20, 2024. The lease term begins on August 15, 2024 and continues for a period of 12 months, ending on August 14, 2025. Tenant shall pay a security deposit of $2,400.00 before moving in. Monthly rent is $1,200.00."
	visa  = "UNITED STATES OF AMERICA VISA Issuing Post Name SHANGHAI Surname DOE Visa Type /Class R F2 Entries M Issue Date Expiration Date 01JUL2022 30JUN2027 Annotation"
)

func TestAsk(t *testing.T) {
	files := []Source{
		{Hit: Hit{Path: "/me/Home/lease 2024.pdf"}, body: lease},
		{Hit: Hit{Path: "/me/Papers/scan0001.jpg"}, body: visa},
		{Hit: Hit{Path: "/me/old visa.jpg"}, body: "VISA Type F2 Expiration Date 30 JUN 2021"},
		{Hit: Hit{Path: "/me/租房合同.docx"}, body: "房屋租赁合同 租期自 2023 年 3 月 1 日起至 2024 年 2 月 29 日止，押金 3000 元"},
		{Hit: Hit{Path: "/me/insurance.pdf"}, body: "Auto Insurance Policy Vehicle Policy period: 02/08/2026 to 02/08/2027"},
		{Hit: Hit{Path: "/me/novel.txt"}, body: "He went to the car and waited until May 1, 2020."},
	}
	for q, want := range map[string]struct{ path, date, text string }{
		"when did i rent my apartment?":        {"/me/Home/lease 2024.pdf", "2024-08-15", ""},
		"When does my lease end":               {"/me/Home/lease 2024.pdf", "2025-08-14", ""},
		"when does my F-2 visa expire?":        {"/me/Papers/scan0001.jpg", "2027-06-30", ""},
		"我的 F-2 签证什么时候到期？":                     {"/me/Papers/scan0001.jpg", "2027-06-30", ""},
		"我的F2签证什么时候到期":                         {"/me/Papers/scan0001.jpg", "2027-06-30", ""},
		"how much was the deposit in my lease": {"/me/Home/lease 2024.pdf", "", "$2,400.00"},
		"when does my car insurance expire":    {"/me/insurance.pdf", "", "02/08/2027"},
		"汽车保险什么时候到期":                           {"/me/insurance.pdf", "", "02/08/2027"},
	} {
		x := read(q)
		var list []Source
		for _, f := range files {
			if f.score = x.score(f.Path, f.body); f.score > 0 {
				list = append(list, f)
			}
		}
		got, a := x.reply(list)
		if a == nil || len(got) == 0 {
			t.Errorf("%s: no answer, %d files", q, len(got))
			continue
		}
		if got[0].Path != want.path || a.Date != want.date || want.text != "" && a.Text != want.text || !strings.Contains(got[0].Mark, a.Text) {
			t.Errorf("%s: %s %+v %q|%q|%q", q, got[0].Path, a, got[0].Before, got[0].Mark, got[0].After)
		}
	}
	// the question of the Chinese contract, which has both dates in one sentence
	for _, end := range []bool{false, true} {
		d, ok := told(files[3].body, end)
		if want := map[bool]string{false: "2023-03-01", true: "2024-02-29"}[end]; !ok || d.at.Format("2006-01-02") != want {
			t.Error(end, d.at)
		}
	}
	for text, want := range map[string][2]string{
		"Term: 08/15/2024 - 08/14/2025 Landlord":             {"2024-08-15", "2025-08-14"},
		"DOB 05/20/1990 ISS 06/25/2023 EXP 06/25/2028":       {"2023-06-25", "2028-06-25"},
		"租期：2024.08.15-2025.08.14":                           {"2024-08-15", "2025-08-14"},
		"Date of issue 12 JAN 2020 Date of birth 3 MAY 1990": {"2020-01-12", ""},
	} {
		for i, end := range []bool{false, true} {
			got := ""
			if d, ok := told(lower(text), end); ok {
				got = d.at.Format("2006-01-02")
			}
			if got != want[i] {
				t.Errorf("%s: %v %s", text, end, got)
			}
		}
	}
	// a date nobody says the meaning of is no answer, though the file is still found
	x := read("when was the picnic")
	f := Source{Hit: Hit{Path: "/me/a.txt"}, body: "Picnic list 2024-05-01 bread"}
	f.score = x.score(f.Path, f.body)
	if got, a := x.reply([]Source{f}); a != nil || len(got) != 1 || got[0].Mark != "Picnic" {
		t.Error(got, a)
	}
	if x := read("what is it?"); len(x.like()) != 0 {
		t.Error(x.like())
	}
}

func TestStamps(t *testing.T) {
	for s, want := range map[string]string{"aug 15, 2024": "2024-08-15", "15 august 2024": "2024-08-15", "30jun2027": "2027-06-30", "2024/8/5": "2024-08-05", "25/12/2024": "2024-12-25", "2024 年 8 月 15 日": "2024-08-15", "sept. 3rd, 2024": "2024-09-03", "2024-02-31": "", "1.2.3.4": "", "2024-13-01": ""} {
		got := ""
		if l := stamps(s); len(l) > 0 {
			got = l[0].at.Format("2006-01-02")
		}
		if got != want {
			t.Errorf("%s: %s", s, got)
		}
	}
}
