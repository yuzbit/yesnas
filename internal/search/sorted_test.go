package search

import "testing"

func TestSortOut(t *testing.T) {
	for _, c := range []struct {
		path, body, group, kind string
		sure                    bool
		begin, end              string
	}{
		{"/me/Lease 2024.pdf", lease, "home", "lease", true, "2024-08-15", "2025-08-14"},
		{"/me/scan0001.jpg", visa, "id", "visa", true, "2022-07-01", "2027-06-30"},
		{"/me/租房合同.docx", "房屋租赁合同 租期自 2023 年 3 月 1 日起至 2024 年 2 月 29 日止，押金 3000 元", "home", "lease", true, "2023-03-01", "2024-02-29"},
		{"/me/a.pdf", "Auto Insurance Policy Policy number 12 Vehicle Premium $900 Policy period: 02/08/2026 to 02/08/2027", "cover", "autocover", true, "2026-02-08", "2027-02-08"},
		{"/me/b.pdf", "Auto Insurance Policy Policy number 12 Premium Policy period: 02/08/2026 to 02/08/2027", "cover", "autocover", true, "", ""},
		{"/me/W-2_2023.pdf", "", "bank", "tax", false, "", ""},
		{"/me/W-2_2023.pdf", "Wage and Tax Statement Employer identification number Federal income tax withheld", "bank", "tax", true, "", ""},
		{"/me/c.pdf", "RECEIPT Coffee qty 2 Subtotal $8.00 Total $8.60 Visa ending 1234", "money", "receipt", true, "", ""},
		{"/me/体检报告.pdf", "姓名 医院 科室 参考范围", "health", "checkup", true, "", ""},
		{"/me/简历.docx", "教育背景 工作经历 技能 驾照", "work", "resume", true, "", ""},
		{"/me/Resume.pdf", "Jane Doe Experience Education Skills Developed an insurance claims system", "work", "resume", true, "", ""},
		{"/me/服务合同.docx", "技术服务合同 甲方 乙方 合同期限自 2026 年 1 月 1 日起至 2027 年 3 月 31 日止 违约责任", "deal", "contract", true, "2026-01-01", "2027-03-31"},
		{"/me/scan.pdf", "NON-DISCLOSURE AGREEMENT This agreement is made between the parties. Whereas the effective date is January 5, 2026", "deal", "contract", true, "2026-01-05", ""},
		{"/me/Service Agreement.pdf", "Service Agreement between Party A and Party B. Invoices are due in 30 days. Governing law", "deal", "contract", true, "", ""},
		{"/me/劳动合同.pdf", "劳动合同书 甲方 用人单位 乙方 违约 条款 生效", "work", "job", true, "", ""},
		{"/me/a.txt", "They came to an agreement and went home.", "", "", false, "", ""},
		{"/me/novel.txt", "He went to the car and waited until May 1, 2020.", "", "", false, "", ""},
		{"/me/street.jpg", "VISA welcome here open until late every day of the week", "", "", false, "", ""},
		{"/me/notes.md", "", "", "", false, "", ""},
	} {
		got := sortOut(c.path, c.body, imageExt.MatchString(c.path))
		if got.Group != c.group || got.Kind != c.kind || got.Sure != c.sure || got.Begin != c.begin || got.End != c.end {
			t.Errorf("%s: %+v", c.path, got)
		}
	}
	if got := sortOut("/me/scan0001.jpg", visa, true); got.Class != "F-2" {
		t.Error(got.Class)
	}
	for _, k := range sorts {
		if zhSorts[k.id] == "" || signs[k.group] == nil {
			t.Error(k.id)
		}
	}
}

func TestConfirmed(t *testing.T) {
	read := Paper{Name: "a.pdf", Group: "id", Kind: "visa", Class: "F-2", Begin: "2022-07-01", End: "2027-06-30"}
	if got := (choice{group: "id"}).on(read); got.End != read.End || got.Class != "F-2" || !got.Sure {
		t.Errorf("%+v", got)
	}
	if got := (choice{group: "work"}).on(read); got.Kind != "" || got.End != "" {
		t.Errorf("%+v", got)
	}
	if got := (choice{group: "id", kind: "permit", end: "2029-03-11"}).on(read); got.Kind != "permit" || got.Class != "" || got.Begin != "" || got.End != "2029-03-11" {
		t.Errorf("%+v", got)
	}
}

func TestDayOrMonthFirst(t *testing.T) {
	for s, want := range map[string]string{
		"02/08/2026": "", "02/08/2026 25/12/2026": "2026-08-02", "02/08/2026 12/25/2026": "2026-02-08", "$5 02/08/2026": "2026-02-08", "$5 02/08/2026 25/12/2026": "2026-08-02",
		"02/08/2026 25/12/2026 12/25/2026": "",
	} {
		got := ""
		if l := stamps(s); !l[0].vague {
			got = l[0].at.Format("2006-01-02")
		}
		if got != want {
			t.Errorf("%s: %s", s, got)
		}
	}
}
