// 3D 白模体型档案：选项、标签与“从外貌描述推测”。
// 推测结果只用于预填表单，必须由人工确认保存，不会自动写入角色事实。

export const bodyBuildOptions = [
  { value: 'slim', label: '瘦' },
  { value: 'average', label: '匀称' },
  { value: 'strong', label: '壮' },
  { value: 'heavy', label: '胖' },
]

export const bodyAgeGroupOptions = [
  { value: 'child', label: '儿童' },
  { value: 'teen', label: '少年' },
  { value: 'adult', label: '成年' },
  { value: 'elder', label: '老年' },
]

export const bodyProportionOptions = [
  { value: 'realistic', label: '写实' },
  { value: 'anime', label: '动漫' },
]

export const BODY_HEIGHT_MIN = 0.5
export const BODY_HEIGHT_MAX = 2.6

const labelOf = (options, value) => options.find(option => option.value === value)?.label || ''

export function emptyBodyProfile() {
  return { body_height: '', body_build: '', body_age_group: '', body_proportion: '' }
}

export function bodyProfileForm(ch = {}) {
  return {
    body_height: Number(ch.body_height) > 0 ? String(ch.body_height) : '',
    body_build: ch.body_build || '',
    body_age_group: ch.body_age_group || '',
    body_proportion: ch.body_proportion || '',
  }
}

// 返回 { payload } 或 { error }；身高留空表示未设定。
export function bodyProfilePayload(form) {
  const raw = String(form?.body_height ?? '').trim()
  let height = 0
  if (raw) {
    height = Number(raw)
    if (!Number.isFinite(height) || height < BODY_HEIGHT_MIN || height > BODY_HEIGHT_MAX) {
      return { error: `身高需在 ${BODY_HEIGHT_MIN}–${BODY_HEIGHT_MAX} 米之间，或留空` }
    }
  }
  return { payload: {
    body_height: Math.round(height * 100) / 100,
    body_build: form?.body_build || '',
    body_age_group: form?.body_age_group || '',
    body_proportion: form?.body_proportion || '',
  } }
}

export function bodyProfileSummary(ch, projectProportion = '') {
  if (!ch) return ''
  const parts = []
  if (Number(ch.body_height) > 0) parts.push(`${Number(ch.body_height).toFixed(2)}m`)
  if (ch.body_build) parts.push(labelOf(bodyBuildOptions, ch.body_build))
  if (ch.body_age_group) parts.push(labelOf(bodyAgeGroupOptions, ch.body_age_group))
  const proportion = ch.body_proportion || ''
  if (proportion) parts.push(labelOf(bodyProportionOptions, proportion))
  else if (parts.length && projectProportion) parts.push(`${labelOf(bodyProportionOptions, projectProportion)}（项目默认）`)
  return parts.join(' · ')
}

const cnDigits = { 零: 0, 〇: 0, 一: 1, 二: 2, 两: 2, 三: 3, 四: 4, 五: 5, 六: 6, 七: 7, 八: 8, 九: 9 }

function parseChineseHeight(text) {
  // 一米八、一米七五、一米八五、两米
  const m = text.match(/([一两二])米([零〇一二三四五六七八九])?([零〇一二三四五六七八九])?/)
  if (!m) return 0
  const meters = cnDigits[m[1]]
  if (!m[2]) return meters
  const tenths = cnDigits[m[2]]
  const hundredths = m[3] ? cnDigits[m[3]] : 0
  return meters + tenths / 10 + hundredths / 100
}

// 从外貌、体型等文字里推测体型档案。每一项都带出处原文片段，供人工确认。
export function suggestBodyProfileFromText(...texts) {
  const text = texts.filter(Boolean).join('\n')
  const suggestion = {}
  const evidence = {}
  if (!text.trim()) return { suggestion, evidence }

  let height = 0
  let source = ''
  const cm = text.match(/(?:身高|身长|个子)?\s*(\d{3})\s*(?:cm|厘米|公分)/i)
  const meter = text.match(/(?:身高|身长)\s*(\d(?:\.\d{1,2})?)\s*(?:m|米)/i) || text.match(/(\d\.\d{1,2})\s*(?:m|米)/i)
  if (cm) { height = Number(cm[1]) / 100; source = cm[0] }
  else if (meter) { height = Number(meter[1]); source = meter[0] }
  else {
    const cn = parseChineseHeight(text)
    if (cn) { height = cn; source = text.match(/[一两二]米[零〇一二三四五六七八九]{0,2}/)[0] }
  }
  if (height >= BODY_HEIGHT_MIN && height <= BODY_HEIGHT_MAX) {
    suggestion.body_height = String(Math.round(height * 100) / 100)
    evidence.body_height = source
  }

  const buildRules = [
    ['heavy', /(肥胖|肥硕|胖|臃肿|大腹便便|圆滚)/],
    ['strong', /(魁梧|壮硕|健壮|强壮|结实|虎背熊腰|膀大腰圆|肌肉)/],
    ['slim', /(瘦削|消瘦|瘦弱|纤瘦|清瘦|纤细|单薄|瘦)/],
    ['average', /(匀称|中等身材|身材适中)/],
  ]
  for (const [value, re] of buildRules) {
    const m = text.match(re)
    if (m) { suggestion.body_build = value; evidence.body_build = m[0]; break }
  }

  // 数字岁数前不能紧跟其他数字，避免“十五岁”里的“五岁”被当作儿童。
  const ageRules = [
    ['elder', /(老者|老人|老妇|老妪|白发苍苍|年迈|花甲|古稀|耄耋|(?<![一二三四五六七八九十\d])[六七八九]十[一二三四五六七八九]?多?岁|(?<!\d)[6-9]\d岁)/],
    ['adult', /(青年|中年|成年|(?<![一二三四五六七八九十\d])[二三四五]十[一二三四五六七八九]?(?:多|出头)?岁|(?<!\d)[2-5]\d岁)/],
    ['teen', /(少年|少女|(?<![一二三四五六七八九十\d])十[三四五六七八九]岁|(?<!\d)1[3-9]岁)/],
    ['child', /(孩童|幼童|儿童|小孩|稚童|女童|男童|(?<![一二三四五六七八九十\d])(?:[三四五六七八九十]|十[一二])岁|(?<!\d)(?:[3-9]|1[0-2])岁)/],
  ]
  for (const [value, re] of ageRules) {
    const m = text.match(re)
    if (m) { suggestion.body_age_group = value; evidence.body_age_group = m[0]; break }
  }
  return { suggestion, evidence }
}
