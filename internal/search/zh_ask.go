package search

// Chinese phrasings understood in questions, kept apart so the parser itself is English only.

const (
	zhAskEnd   = `到期|过期|失效|截止|有效期|什么时候结束|续(?:签|约|保|费)`
	zhAskWhen  = `什么时候|啥时候|何时|哪天|哪一?年|哪个?月|几号|几月|日期|多久`
	zhAskMoney = `多少钱|多少|金额|价格|费用`
	// what a question is made of besides its subject
	zhAskWords = `请问|帮我|给我|查一?下|查查|找一?下|找出?|看看|告诉我|我们家?|我家|我的?|你|是不是|是|的|了|吗|呢|在哪里?|哪里|哪个|哪些|哪|什么|怎么|有没有|有|还|会|要|开始|一共|总共|今年|去年|叫|里|那?份|那?张`

	zhCueBegin = `起租|起始|开始|生效|签发|自|从|起`
	zhCueEnd   = `到期|届满|截止|有效期至|有效期限|有效期|失效|至|止`
	zhCueBirth = `出生|生日`
	zhCueSpan  = `租期|期限|期间|保期`
	zhDate     = `(\d{4})\s*年\s*(\d{1,2})\s*月\s*(\d{1,2})\s*日`
	zhMoney    = `\d[\d,]*(?:\.\d+)?\s*(?:万?元|块)`
)

// The words of each topic, in the order of topics in ask.go: first how it is asked for, then how it is written in files.
var zhTopics = [][2]string{
	{`租(?:的|了)?(?:房子?|公寓)|房子|房租|租约|租赁|租房`, `租赁|租房|房屋租|出租|承租|租约`},
	{`签证`, `签证`},
	{`护照`, `护照`},
	{`驾照|驾驶证`, `驾驶证|驾照`},
	{`身份证`, `身份证`},
	{`保险|保单`, `保险|保单`},
	{`车子?|汽车`, `汽车|车辆|机动车`},
	{`押金`, `押金|保证金`},
	{`保修`, `保修|质保`},
	{`电费`, `电费`},
	{`税表|报税|税`, `税`},
	{`体检`, `体检`},
	{`合同|协议`, `合同|协议`},
}
