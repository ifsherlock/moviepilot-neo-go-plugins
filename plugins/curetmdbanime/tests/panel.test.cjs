'use strict'
const test = require('node:test')
const assert = require('node:assert/strict')
const { parseRules, previewInput, proxyAddress, validateSources, showPreview, request } = require('../ui/panel.js')
const { createBridge } = require('../ui/bridge.js')
const { mappingInput, mergeMapping, showSeries, showHistory } = require('../ui/panel.js')

const mapping = { tmdb_id: '123456', source_season: '1', source_episode: '13', season: '2', episode: '1', count: '12' }

test('添加映射生成 tv.json include，并保留其他作品和所有未知字段，不修改原草稿', () => {
  const draft = { '42': { seasons: [{ season_number: 1, episode_count: 9 }], extra: ['保留'] },
    '123456': { name: '草稿标题', custom: { nested: true }, seasons: [
      { season_number: 1, episode_count: 12, unknown: '保留' },
      { season_number: 2, episode_count: 24, unknown: { a: 1 }, include: [
        { order: 13, season_number: 3, episode_number: 1, count: 12, custom: true },
      ] },
    ] } }
  const before = JSON.stringify(draft)
  const merged = mergeMapping(draft, mapping)
  assert.equal(JSON.stringify(draft), before)
  assert.deepEqual(merged['42'], draft['42'])
  assert.deepEqual(merged['123456'].custom, { nested: true })
  assert.equal(merged['123456'].name, '草稿标题')
  assert.deepEqual(merged['123456'].seasons[0], draft['123456'].seasons[0])
  const target = merged['123456'].seasons[1]
  assert.deepEqual(target.unknown, { a: 1 })
  assert.deepEqual(target.include[0], draft['123456'].seasons[1].include[0])
  assert.deepEqual(target.include[1], { order: 1, season_number: 1, episode_number: 13, count: 12 })
  assert.equal(target.episode_count, 24)
})

test('新作品、新季与已有季的扩容使用目标末集，允许特别篇', () => {
  assert.deepEqual(mergeMapping({}, mapping), { '123456': { seasons: [
    { season_number: 2, episode_count: 12, include: [{ order: 1, season_number: 1, episode_number: 13, count: 12 }] },
  ] } })
  const draft = { '123456': { seasons: [{ season_number: 0, episode_count: 2, extra: 1 }] } }
  const merged = mergeMapping(draft, { ...mapping, source_season: 0, season: 0, episode: 3 })
  assert.equal(merged['123456'].seasons[0].episode_count, 14)
  assert.equal(merged['123456'].seasons[0].extra, 1)
})

test('拒绝源与目标重叠，不覆盖已有映射；其他作品引用允许同编号', () => {
  const initial = mergeMapping({}, mapping)
  assert.throws(() => mergeMapping(initial, mapping), /目标.*重叠/)
  assert.throws(() => mergeMapping(initial, { ...mapping, season: 3 }), /源季集已被映射/)
  const external = { '123456': { seasons: [{ season_number: 3, episode_count: 12, include: [
    { tmdbid: 42, order: 1, season_number: 1, episode_number: 13, count: 12, extra: true },
  ] }] } }
  assert.doesNotThrow(() => mergeMapping(external, mapping))
  assert.throws(() => mergeMapping(initial, { ...mapping, source_episode: 24, season: 3 }), /源季集/)
  assert.doesNotThrow(() => mergeMapping(initial, { ...mapping, source_episode: 25, season: 3 }))
})

test('表单限制与核心范围一致，无效草稿不会被替换成空规则', () => {
  for (const [key, value] of [['tmdb_id', 0], ['count', 0], ['source_episode', 0], ['episode', 0], ['season', -1], ['count', 100001]]) {
    assert.throws(() => mappingInput({ ...mapping, [key]: value }))
  }
  assert.throws(() => mergeMapping({}, { ...mapping, source_episode: 99999 }), /连续集号/)
  assert.throws(() => mergeMapping({}, { ...mapping, episode: 99999 }), /连续集号/)
  assert.throws(() => mergeMapping({ '123456': { extra: true } }, mapping), /seasons/)
  assert.throws(() => mergeMapping({ '123456': { seasons: [{ season_number: 1, episode_count: 99999 }] } }, mapping), /全剧/)
  assert.throws(() => mergeMapping(parseRules('{无效草稿'), mapping), SyntaxError)
})

test('映射详情和真实记录展示来源、季集、警告与未就绪错误，文本不作为 HTML 执行', t => {
  function node() {
    return { children: [], append(...items) { this.children.push(...items) }, replaceChildren(...items) { this.children = items } }
  }
  global.document = { createElement: node }
  t.after(() => { delete global.document })
  const result = node()
  const text = node => [node.textContent || '', ...node.children.map(text)].join(' ')
  showSeries(result, { tmdb_id: 123456, title: '<script>片名</script>', source: 'TVDB', rule_source: '本地', ready: true,
    mappings: [{ source_season: 1, source_episode: 13, season: 2, episode: 1 }], warnings: ['警告'] })
  for (const expected of ['<script>片名</script>', 'TVDB', '本地', 'S01 E13', 'S02 E01', '已映射', '警告']) {
    assert.ok(text(result).includes(expected), expected)
  }
  showSeries(result, { tmdb_id: 123456, ready: false, error: '密钥缺失' })
  assert.match(text(result), /密钥缺失.*尚未就绪/)
  assert.ok(!text(result).includes('S01 E13'))
  showHistory(result, [{ tmdb_id: 123456, title: '真实作品', time: '2026-12-21', scene: 'organize',
    original: { season: 1, episodes: [13] }, segments: [{ season: 2, episodes: [1] }], updated: true,
    source: '本地', reason: '人工映射', warnings: ['注意'] }])
  for (const expected of ['真实作品', 'organize', 'S01 E13', 'S02 E01', '人工映射', '注意']) assert.ok(text(result).includes(expected))
  assert.ok(!text(result).includes('仅预览'))
  showHistory(result, [])
  assert.match(text(result), /暂无真实处理记录/)
})

const example = {
  '123456': { seasons: [
    { season_number: 1, episode_count: 12 },
    { season_number: 2, episode_count: 12, include: [
      { order: 1, season_number: 1, episode_number: 13, count: 12 },
    ] },
  ] },
}

test('页面中的 tv.json 示例可解析，保留原始季集范围', () => {
  const html = require('node:fs').readFileSync(require.resolve('../ui/index.html'), 'utf8')
  const text = html.split('<pre id="ruleExample">')[1].split('</pre>')[0]
  assert.deepEqual(parseRules(text), example)
})

test('空规则统一转为对象，兼容旧空数组，拒绝其他数组和非对象', () => {
  assert.deepEqual(parseRules('{}'), {})
  assert.deepEqual(parseRules(' [ ] '), {})
  for (const text of ['[{}]', 'null', 'true', '123456', '"{}"']) {
    assert.throws(() => parseRules(text), /JSON 对象/)
  }
  assert.throws(() => parseRules('[,]'), SyntaxError)
})

test('作品键必须是正整数 TMDB ID', () => {
  for (const id of ['0', '0123', 'abc', '-1', '12.5', '1e2', '__proto__']) {
    assert.throws(() => parseRules(JSON.stringify({ [id]: {} })), /TMDB ID/)
  }
})

test('预览支持特别篇、中文分隔符和多集，拒绝缺失集号和不安全整数', () => {
  const values = { tmdb_id: '123', season: '0', episodes: '00， 01,2 3', title: ' 片名 ', publish_time: '' }
  assert.deepEqual(previewInput(values), { tmdb_id: 123, season: 0, episodes: [0, 1, 2, 3], title: '片名', publish_time: '' })
  for (const episodes of ['1,,2', '1,', '', '-1', '1.5', '1e3', '9007199254740992']) {
    assert.throws(() => previewInput({ ...values, episodes }), /集号/)
  }
  assert.throws(() => previewInput({ ...values, tmdb_id: '0' }), /TMDB/)
})

test('分季表地址固定回环主机，只接受后端允许的端口，交由 Neo 补上 /3', () => {
  for (const port of ['1024', '19091', '65535']) {
    assert.equal(proxyAddress(port), 'http://127.0.0.1:' + port)
  }
  for (const port of ['', '1023', '65536', '-1', '1e4', '19091/3', '19091@host', 'example.org']) {
    assert.equal(proxyAddress(port), '')
  }
})

test('来源校验拦截重复 ID、非网页协议和带凭据的地址', () => {
  const src = { id: 'a', name: '示例', enabled: true, url: 'https://example.org/tv.json' }
  validateSources([src])
  assert.throws(() => validateSources([src, src]), /重复/)
  for (const url of ['file:///tmp/test', 'https://user@example.org/', 'not a URL']) {
    assert.throws(() => validateSources([{ ...src, url }]), /地址/)
  }
})

test('官方桥传递 JSON 请求，HTTP 失败和业务失败都要返回原始错误', async t => {
  let message, sent, reply
  const win = {
    addEventListener(type, handler) { if (type === 'message') message = handler },
    removeEventListener() {},
    parent: { postMessage(packet) {
      if (packet.type !== 'request') return
      sent = packet.payload
      message({ source: win.parent, data: { ...packet, type: 'response', ok: true, data: reply } })
    } },
  }
  global.window = win
  win.mpPluginBridge = createBridge(win)
  t.after(() => { win.mpPluginBridge.destroy(); delete global.window })
  reply = { ok: true, status: 200, body: JSON.stringify({ success: true, data: { rules: example } }) }
  const loaded = await request('/rules')
  assert.deepEqual(loaded.rules, example)
  assert.deepEqual(await request('/rules', 'PUT', loaded), { rules: example })
  assert.deepEqual(sent, { method: 'PUT', path: '/rules', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ rules: example }) })
  reply.body = JSON.stringify({ success: false, message: '校验失败' })
  await assert.rejects(request('/rules'), /校验失败/)
  reply = { ok: false, status: 502, body: JSON.stringify({ success: false, message: '同步失败' }) }
  await assert.rejects(request('/sync', 'POST', {}), /502.*同步失败/)
  reply.body = 'Bad Gateway'
  await assert.rejects(request('/status'), /502.*JSON/)
})

test('预览同时展示原集、跨季目标和警告，下一次无调整时清掉旧结果', t => {
  function node() {
    return { children: [], append(...items) { this.children.push(...items) }, replaceChildren(...items) { this.children = items } }
  }
  global.document = { createElement: node }
  t.after(() => { delete global.document })
  const result = node()
  const input = { season: 1, episodes: [12, 13] }
  showPreview(result, input, { updated: true, segments: [{ season: 1, episodes: [12] }, { season: 2, episodes: [1] }],
    source: '本地', reason: '分季', warnings: ['<b>警告</b>'] })
  const [from, arrow, to] = result.children[1].children
  assert.equal(from.textContent, 'S01 E12、E13')
  assert.equal(arrow.textContent, '→')
  assert.deepEqual(to.children.map(n => n.textContent), ['S01 E12', 'S02 E01'])
  assert.equal(result.children[4].children[0].textContent, '<b>警告</b>')
  showPreview(result, input, { updated: false, segments: [], reason: '未命中' })
  assert.equal(result.children.length, 4)
  assert.equal(result.children[1].children[2].children[0].textContent, from.textContent)
})
