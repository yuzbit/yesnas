package search

// Chinese names and words of the documents in sorted.go, by the same keys.

var zhSorts = map[string]string{
	"declaration": `声明书?|承诺书|委托书|授权书|公证书`, "visa": `签证`, "passport": `护照`, "license": `驾驶证|驾照|行驶证`, "permit": `居住证|居留许可|绿卡|工卡`, "status": `入境记录|资格证明`,
	"idcard": `身份证|社保卡`, "certificate": `出生证明|出生医学证明|结婚证|户口`,
	"autocover": `车险|汽车保险|机动车.{0,8}保险|交强险`, "healthcover": `医疗保险|健康保险|健康险|医疗险|医保`, "homecover": `房屋保险|家财险|租客保险`, "insurance": `保险|保单`,
	"lease": `租赁合同|租房合同|租约|续租|房屋租`, "utility": `电费|水费|燃气费|物业费|宽带费|水电`, "property": `房产证|不动产|房贷|购房合同`,
	"warranty": `保修|质保`, "receipt": `收据|小票|购物凭证`, "invoice": `发票`,
	"tax": `报税|税表|个税|完税|纳税`, "statement": `银行流水|对账单|银行账单|信用卡账单`,
	"checkup": `体检|化验|检查报告|检验报告|病历|诊断`, "vaccine": `疫苗|接种`, "prescription": `处方|药方`,
	"resume": `简历`, "payslip": `工资单|工资条|薪资单`, "job": `劳动合同|录用通知|聘用|在职证明`, "school": `成绩单|毕业证|学位证|课程表|作业|论文`, "project": `会议纪要|项目(?:计划|方案|资料|报告)`,
	"contract": `合同|协议|合约|备忘录`,
}

var zhSigns = map[string]string{
	"id": `姓名|性别|国籍|出生日期|签发机关|签发日期|有效期|证件号码`, "home": `出租方|承租方|甲方|乙方|租金|押金|用电量|抄表`,
	"cover": `保单号|保险费|保费|被保险人|投保人|理赔|保险期间`, "money": `合计|小计|数量|单价|应付|实付|订单号|购买方`,
	"bank": `账号|余额|应纳税|扣缴|交易日期|开户行`, "health": `患者|医生|医院|科室|剂量|参考范围`,
	"work": `工作经历|教育背景|技能|用人单位|应发|实发|学分|学期|大学|议题`,
	"deal": `甲方|乙方|双方|违约|生效|签字|盖章|协商|条款|保密`,
}
