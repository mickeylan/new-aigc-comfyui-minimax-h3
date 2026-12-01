import test from 'node:test'
import assert from 'node:assert/strict'
import { bodyProfileForm, bodyProfilePayload, bodyProfileSummary, suggestBodyProfileFromText } from '../src/utils/characterBody.js'

test('体型档案表单与提交载荷：留空=未设定，越界身高被拒', () => {
  assert.deepEqual(bodyProfileForm({ body_height: 0 }), { body_height: '', body_build: '', body_age_group: '', body_proportion: '' })
  assert.equal(bodyProfileForm({ body_height: 1.75, body_build: 'slim' }).body_height, '1.75')
  assert.deepEqual(bodyProfilePayload({ body_height: '', body_build: 'strong' }).payload, { body_height: 0, body_build: 'strong', body_age_group: '', body_proportion: '' })
  assert.equal(bodyProfilePayload({ body_height: '1.756' }).payload.body_height, 1.76)
  assert.ok(bodyProfilePayload({ body_height: '3' }).error)
  assert.ok(bodyProfilePayload({ body_height: 'abc' }).error)
})

test('体型摘要：角色未设比例时标注项目默认', () => {
  assert.equal(bodyProfileSummary({ body_height: 1.8, body_build: 'strong', body_age_group: 'adult' }, 'anime'), '1.80m · 壮 · 成年 · 动漫（项目默认）')
  assert.equal(bodyProfileSummary({ body_proportion: 'realistic' }), '写实')
  assert.equal(bodyProfileSummary({}), '')
})

test('从外貌文字推测体型：带出处，不越界、不误判', () => {
  const a = suggestBodyProfileFromText('身高一米八五，虎背熊腰，三十出头岁的中年汉子')
  assert.equal(a.suggestion.body_height, '1.85')
  assert.equal(a.suggestion.body_build, 'strong')
  assert.equal(a.evidence.body_build, '虎背熊腰')
  assert.equal(a.suggestion.body_age_group, 'adult')

  const b = suggestBodyProfileFromText('十五岁少女，身形纤细，约160cm')
  assert.equal(b.suggestion.body_height, '1.6')
  assert.equal(b.suggestion.body_build, 'slim')
  assert.equal(b.suggestion.body_age_group, 'teen')

  const c = suggestBodyProfileFromText('白发苍苍的老者，1.68米')
  assert.equal(c.suggestion.body_height, '1.68')
  assert.equal(c.suggestion.body_age_group, 'elder')

  assert.equal(suggestBodyProfileFromText('七岁的小孩').suggestion.body_age_group, 'child')
  assert.equal(suggestBodyProfileFromText('身高 400cm 的巨像').suggestion.body_height, undefined)
  assert.deepEqual(suggestBodyProfileFromText('', null), { suggestion: {}, evidence: {} })
})
