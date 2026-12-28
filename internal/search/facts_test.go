package search

import "testing"

func TestFacts(t *testing.T) {
	for _, c := range []struct {
		path, body                         string
		kind, who, store, item, total, day string
		end                                string
	}{
		{"/me/a.jpg", "UNITED STATES OF AMERICA PASSPORT Surname / Nom / Apellidos DOE Given Names / Prénoms / Nombres JANE ANN Nationality UNITED STATES OF AMERICA Date of birth 02 Feb 1990 Date of issue 09 May 2021 Date of expiration 08 May 2031 P<USADOE<<JANE<ANN<<<<<<<<<<<<<<<<<<<<<<<<<< 1234567897USA9002023F3105087<<<<<<<<<<<<<<06", "passport", "Jane Ann Doe", "", "", "", "2021-05-09", "2031-05-08"},
		{"/me/护照.jpg", "中华人民共和国 护照 PASSPORT 姓名/Name 张三 ZHANG, SAN 性别/Sex 男/M 签发日期 09 5月/MAY 2021 有效期至 08 5月/MAY 2031", "passport", "张三", "", "", "", "2021-05-09", "2031-05-08"},
		{"/me/b.jpg", "CALIFORNIA USA DRIVER LICENSE DL Y1234567 EXP 06/12/2029 LN DOE FN JOHN ALLEN 2570 24TH STREET DOB 08/31/1977 ISS 08/31/2024 SEX M", "license", "John Allen Doe", "", "", "", "2024-08-31", "2029-06-12"},
		{"/me/c.jpg", "DRIVER LICENSE 1 SAMPLE 2 JANE 8 123 MAIN ST 4b EXP 06/13/2029 SEX F DOB 01/15/1990", "license", "Jane Sample", "", "", "", "", "2029-06-13"},
		{"/me/身份证.jpg", "姓名 李小明 性别 男 民族 汉 出生 1990年1月2日 公民身份号码 签发机关 有效期限 2015.03.02-2035.03.02", "idcard", "李小明", "", "", "", "2015-03-02", "2035-03-02"},
		{"/me/form.jpg", "身份证 姓名 性别 国籍 出生日期", "idcard", "", "", "", "", "", ""},
		{"/me/Invoice.pdf", "Best Buy INVOICE Order Date: March 3, 2025 Sony WH-1000XM5 Headphones 349.99 Qty 1 Warranty: 1 year Subtotal $349.99 Sales tax $28.87 Total $378.86 Amount due $0.00", "invoice", "", "Best Buy", "Sony WH-1000XM5 Headphones", "$378.86", "2025-03-03", "2026-03-03"},
		{"/me/r.jpg", "COSTCO WHOLESALE RECEIPT 11/08/25 12:31 qty 2 SUBTOTAL 80.00 TAX 6.60 TOTAL 86.60 TOTAL NUMBER OF ITEMS SOLD 5 $ Visa ending 1234", "receipt", "", "Costco", "", "$86.60", "2025-11-08", ""},
		{"/me/发票.pdf", "电子发票（普通发票） 开票日期：2025年11月08日 购买方信息 名称：李小明 销售方信息 名称：北京某某电器有限公司 项目名称 规格型号 数量 单价 *电视机*索尼电视机 XR-65 1 台 合计 ¥14158.41 ¥1840.59 价税合计（大写） 壹万伍仟玖佰玖拾玖圆整 （小写）¥15999.00 保修期三年", "invoice", "", "北京某某电器有限公司", "索尼电视机", "¥15999.00", "2025-11-08", "2028-11-08"},
		{"/me/two.pdf", "INVOICE Bill to Jane Extended 2 year warranty available. Total items 3 Total $20.00 03/04/2025 05/06/2025", "invoice", "", "", "", "$20.00", "", ""},
		{"/me/Lease 2024.pdf", lease, "lease", "", "", "", "$1,200.00", "2024-08-15", "2025-08-14"},
		{"/me/体检报告.pdf", "姓名：王芳 女 医院 科室 参考范围", "checkup", "王芳", "", "", "", "", ""},
		{"/me/Electric bill.pdf", "Electric bill Service address Meter kWh Amount due by Jan 5, 2026: $84.12", "utility", "", "", "", "", "", ""},
		{"/me/共同居住声明书.pdf", "共同居住声明书 本人 姓名 张三 性别 男 护照号码 E12345678 有效期 国籍 中国", "declaration", "张三", "", "", "", "", ""},
		{"/me/旅行证补充声明书.pdf", "补充声明 护照 姓名：张三 性别 国籍 出生日期 有效期", "declaration", "张三", "", "", "", "", ""},
	} {
		got := sortOut(c.path, c.body, imageExt.MatchString(c.path))
		if got.Kind != c.kind || got.Who != c.who || got.Store != c.store || got.Item != c.item || got.Total != c.total || got.Begin != c.day || got.End != c.end {
			t.Errorf("%s: %+v", c.path, got)
		}
	}
	if machineDay("1234567897USA9002023F3105081<<<<") != "" {
		t.Error("wrong check digit")
	}
	if !read("我的汽车保险什么时候续费").end {
		t.Error("renewal")
	}
}
