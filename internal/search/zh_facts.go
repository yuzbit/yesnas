package search

import "regexp"

// Chinese words of the forms read in facts.go.

const (
	zhWho     = `(?:姓\s?名|患者(?:姓名)?|被保险人(?:姓名)?|持证人)(?:\s?/?\s?[Nn]ame)?\s?[:：]?\s?(\p{Han}{2,4}?)(?:\s|[,，;；/、]|性\s?别|男|女|民\s?族|出\s?生|国\s?籍|证\s?件|$)`
	zhGrand   = `价\s?税\s?合\s?计|实付(?:款|金额)?|支付金额|订单总[额价]|总金额|应付总额`
	zhPlain   = `合\s?计|总\s?计|总价`
	zhDue     = `应[付缴](?:金额|款)?|应交(?:金额)?`
	zhRent    = `月\s?租\s?金?|每月租金|租金(?:为|标准)?每月`
	zhSmall   = `小\s?写`
	zhBought  = `开票日期|购买日期|购买时间|下单时间|付款时间|交易时间|交易日期|订单日期|销售日期|日期`
	zhYuan    = `元`
	zhYear    = `年`
	zhLasting = `(?:保修|质保)期?(?:限|为|是)?\s?[:：]?\s?(\d{1,2}|[一二两三五十])\s?(年|个月)|(\d{1,2}|[一二两三五十])\s?(年|个月)(?:免费|全国|官方)?(?:保修|质保|联保)`
	zhOffered = `延长|延保|可选|加购|另购`
	zhSeller  = `销\s?售\s?方.{0,12}?名\s?称\s?[:：]?\s?(\S{2,30}?(?:公司|商店|商行|超市|药房|店|厂|中心))`
	zhStores  = `京东|天猫|淘宝|拼多多|苏宁|国美|盒马|沃尔玛|山姆|永辉|大润发|家乐福|星巴克|麦当劳|宜家|小米之家`
	zhWares   = `\*[\p{Han}、]{2,16}\*(\S{2,24})|(?:商品名称|产品名称|货物名称|品名)\s?[:：]?\s?(\S{2,24})`
)

// what stands in the place of a name on forms that weren't filled in
var zhNoName = regexp.MustCompile(`性别|出生|国籍|证件|日期|号码|地址|电话|签名|关系|年龄|身份`)

// the month as a number before its English name
var zhMonthToo = regexp.MustCompile(`\b\d{2} ?\d{1,2} ?月 ?/ ?(?i:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)`)

var zhNumbers = map[string]int{"一": 1, "二": 2, "两": 2, "三": 3, "五": 5, "十": 10}
