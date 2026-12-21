'use strict'

async function request(path, method = 'GET', body) {
  if (!window.mpPluginBridge) throw new Error('无法连接宿主，请重新打开插件面板')
  const response = await window.mpPluginBridge.fetch(path, { method, body })
  let reply
  try {
    reply = await response.json()
  } catch (error) {
    if (!(error instanceof SyntaxError)) throw error
    throw new Error('HTTP ' + response.status + '，插件未返回有效 JSON')
  }
  if (!response.ok || reply?.success !== true) {
    const detail = reply?.message || reply?.error?.message || reply?.error || '插件未报告成功'
    throw new Error(path + '（HTTP ' + response.status + '）' + detail)
  }
  return reply.data
}

function normalizeRules(rules) {
  // 旧版空规则可能是空数组，编辑和提交统一使用 tv.json 对象。
  if (Array.isArray(rules) && rules.length === 0) return {}
  if (!rules || typeof rules !== 'object' || Array.isArray(rules)) {
    throw new Error('请填写以 TMDB ID 为键的 JSON 对象，清空规则请填写 {}')
  }
  for (const id of Object.keys(rules)) {
    if (String(integer(id, '作品的 TMDB ID', 1)) !== id) {
      throw new Error('作品的 TMDB ID 不能包含前导零')
    }
  }
  return rules
}

function parseRules(text) {
  return normalizeRules(JSON.parse(text))
}

function mappingInput(values) {
  const result = {}
  const fields = { tmdb_id: ['TMDB ID', 1], source_season: ['源季号', 0], source_episode: ['源起始集', 1],
    season: ['目标季号', 0], episode: ['目标起始集', 1], count: ['连续集数', 1] }
  for (const [key, [label, minimum]] of Object.entries(fields)) {
    result[key] = integer(String(values[key]).trim(), label, minimum)
    if (key !== 'tmdb_id' && result[key] > 100000) throw new Error(label + '不能超过 100000')
  }
  if (result.episode + result.count - 1 > 100000 || result.source_episode + result.count - 1 > 100000) {
    throw new Error('连续集号不能超过 100000')
  }
  return result
}

function mergeMapping(rules, values) {
  const input = mappingInput(values)
  // 从当前编辑器快照复制，完整保留其他作品及上游扩展字段。
  const next = parseRules(JSON.stringify(rules))
  const id = String(input.tmdb_id)
  if (!Object.hasOwn(next, id)) next[id] = { seasons: [] }
  const series = next[id]
  if (!series || !Array.isArray(series.seasons)) throw new Error('此作品的 seasons 无效，请先修正高级 JSON')
  const overlaps = (a, count, b, size) => a < b + size && b < a + count
  const seen = new Set()
  for (const season of series.seasons) {
    if (!season || !Number.isInteger(season.season_number) || seen.has(season.season_number) ||
        !Number.isInteger(season.episode_count) || season.episode_count < 1 ||
        (season.include !== undefined && !Array.isArray(season.include))) {
      throw new Error('已有季规则无效，请先修正高级 JSON')
    }
    seen.add(season.season_number)
    for (const item of season.include ?? []) {
      if (!item || !Number.isInteger(item.order) || item.order < 1 ||
          !Number.isInteger(item.count ?? 1) || (item.count ?? 1) < 0) {
        throw new Error('已有 include 无效，请先修正高级 JSON')
      }
      const count = item.count || 1
      if (season.season_number === input.season && overlaps(item.order, count, input.episode, input.count)) {
        throw new Error('目标季集与已有映射重叠，请在高级 JSON 中调整')
      }
      const type = item.type || (item.tmdbid != null && item.season_number == null && item.episode_number == null ? 'movie' : 'tv')
      if (type === 'tv' && (item.tmdbid ?? input.tmdb_id) === input.tmdb_id &&
          item.season_number === input.source_season && overlaps(item.episode_number, count, input.source_episode, input.count)) {
        throw new Error('源季集已被映射，请在高级 JSON 中调整')
      }
    }
  }
  let target = series.seasons.find(season => season.season_number === input.season)
  if (!target) {
    target = { season_number: input.season, episode_count: 0, include: [] }
    series.seasons.push(target)
  }
  target.episode_count = Math.max(target.episode_count, input.episode + input.count - 1)
  if (series.seasons.reduce((total, season) => total + season.episode_count, 0) > 100000) {
    throw new Error('全剧总集数不能超过 100000')
  }
  if (!target.include) target.include = []
  target.include.push({ order: input.episode, season_number: input.source_season,
    episode_number: input.source_episode, count: input.count })
  return next
}

function integer(value, label, minimum) {
  const number = Number(value)
  if (!/^[0-9]+$/.test(value) || !Number.isSafeInteger(number) || number < minimum) {
    throw new Error(label + '应为不小于 ' + minimum + ' 的整数')
  }
  return number
}

function proxyAddress(port) {
  if (!/^[0-9]{4,5}$/.test(port) || Number(port) < 1024 || Number(port) > 65535) return ''
  return 'http://127.0.0.1:' + Number(port)
}

function previewInput(values) {
  return {
    tmdb_id: integer(values.tmdb_id.trim(), 'TMDB ID', 1),
    season: integer(values.season.trim(), '源季号', 0),
    episodes: values.episodes.trim().split(/\s*[,，]\s*|\s+/).map(value => integer(value, '集号', 0)),
    title: values.title.trim(),
    publish_time: values.publish_time.trim(),
  }
}

function validateSources(sources) {
  const ids = new Set()
  for (const [index, source] of sources.entries()) {
    const label = '第 ' + (index + 1) + ' 个来源'
    if (!source.id || !source.name) throw new Error(label + '缺少 ID 或名称')
    if (ids.has(source.id)) throw new Error(label + '的 ID 重复，请使用不同的 ID')
    ids.add(source.id)
    const url = URL.canParse(source.url) && new URL(source.url)
    if (!url || !['https:', 'http:'].includes(url.protocol) || url.username || url.password || url.hash) {
      throw new Error(label + '需要不含登录信息或片段的 HTTP 或 HTTPS 地址')
    }
  }
}

function element(tag, text, tone = '') {
  const node = document.createElement(tag)
  node.textContent = text
  node.className = tone
  return node
}

function coordinates({ season, episodes }) {
  const pad = n => String(n).padStart(2, '0')
  return 'S' + pad(season) + ' ' + episodes.map(n => 'E' + pad(n)).join('、')
}

function showPreview(result, input, data) {
  const { updated, segments, source, reason, warnings } = data
  if (typeof updated !== 'boolean' || !Array.isArray(segments) || (updated && !segments.length)) {
    throw new Error('预览结果缺少季集信息')
  }
  const mapping = element('div', '', 'mapping')
  const targets = element('div', '')
  for (const segment of segments.length ? segments : [input]) {
    targets.append(element('div', coordinates(segment)))
  }
  mapping.append(element('strong', coordinates(input)), element('span', '→'), targets)
  const nodes = [element('h2', updated ? '仅预览 · 季集将调整' : '仅预览 · 保留原编号'), mapping,
    element('p', '来源 · ' + (source || '未提供')), element('p', '依据 · ' + (reason || '未提供'))]
  if (warnings?.length) {
    const list = element('ul', '', 'warn')
    for (const warning of warnings) list.append(element('li', warning))
    nodes.push(list)
  }
  result.replaceChildren(...nodes)
  result.hidden = false
}

function showSeries(result, series) {
  const nodes = [element('h2', (series.title || '未命名作品') + ' · TMDB ' + series.tmdb_id),
    element('p', '参考来源 · ' + (series.source || '未提供') + ' / 规则来源 · ' + (series.rule_source || '未提供'))]
  if (series.error) nodes.push(element('p', series.error, 'error'))
  if (!series.ready) nodes.push(element('p', '映射尚未就绪，请稍后再次点击「查看 / 构建映射」。', 'warn'))
  for (const warning of series.warnings ?? []) nodes.push(element('p', warning, 'warn'))
  if (series.seasons?.length) {
    nodes.push(element('p', '目标分季 · ' + series.seasons.map(season =>
      'S' + String(season.season_number).padStart(2, '0') + '（' + season.episode_count + ' 集）').join('、')))
  }
  const mappings = series.mappings ?? []
  if (mappings.length) {
    const wrapper = element('div', '', 'table-scroll')
    const table = element('table', '', 'mapping-table')
    table.append(element('caption', '源季集 → 目标季集（' + mappings.length + ' 集）'))
    const head = element('thead', '')
    const headers = element('tr', '')
    headers.append(element('th', '源季集'), element('th', '目标季集'), element('th', '变化'))
    head.append(headers)
    const body = element('tbody', '')
    for (const item of mappings) {
      const changed = item.source_season !== item.season || item.source_episode !== item.episode
      const row = element('tr', '', changed ? 'changed-row' : '')
      row.append(element('td', coordinates({ season: item.source_season, episodes: [item.source_episode] })),
        element('td', coordinates({ season: item.season, episodes: [item.episode] })),
        element('td', changed ? '已映射' : '编号保持', changed ? 'ok' : ''))
      body.append(row)
    }
    table.append(head, body)
    wrapper.append(table)
    nodes.push(wrapper)
  } else if (series.ready) nodes.push(element('p', '此作品暂无逐集映射。'))
  result.replaceChildren(...nodes)
}

function showHistory(result, entries) {
  const nodes = []
  for (const entry of entries) {
    const card = element('article', '', 'well')
    card.append(element('h2', (entry.title || '未命名作品') + ' · TMDB ' + entry.tmdb_id),
      element('p', entry.time + ' · 场景 ' + entry.scene),
      element('p', entry.updated ? '本次调用已修正季集' : '本次调用保留原编号', entry.updated ? 'ok' : ''))
    const mapping = element('div', '', 'mapping')
    const targets = element('div', '')
    for (const segment of entry.segments?.length ? entry.segments : [entry.original]) {
      targets.append(element('div', coordinates(segment)))
    }
    mapping.append(element('strong', coordinates(entry.original)), element('span', '→'), targets)
    card.append(mapping, element('p', '来源 · ' + (entry.source || '未提供')),
      element('p', '依据 · ' + (entry.reason || '未提供')))
    for (const warning of entry.warnings ?? []) card.append(element('p', warning, 'warn'))
    nodes.push(card)
  }
  result.replaceChildren(...(nodes.length ? nodes : [element('p', '暂无真实处理记录。执行整理等任务后，点击刷新记录。')]))
}

function mount() {
  const byId = id => document.getElementById(id)
  const tabs = Array.from(document.querySelectorAll('[role="tab"]'))
  const forms = { config: byId('settings'), rules: byId('editor'), preview: byId('probe') }
  const sourceList = byId('sources')
  const proxyPort = byId('metadata_proxy_port')
  const proxyEnabled = byId('metadata_proxy_enabled')
  const address = byId('proxyAddress')
  let hasTmdbKey = false
  const providers = ['tmdb', 'tvdb']
  const saved = new Map()
  const loading = new Set()
  let status
  let busy = false
  let active = 'mapping'
  let pendingTab

  function message(id, text, tone = '') {
    const node = byId(id)
    node.className = tone
    node.textContent = text
  }

  function sourceValues(row) {
    const value = name => row.querySelector('.' + name).value.trim()
    return { id: value('id'), name: value('name'), url: value('url'), enabled: row.querySelector('.active').checked }
  }

  function readSettings() {
    const config = {
      enabled: byId('enabled').checked,
      auto_enabled: byId('auto_enabled').checked,
      metadata_proxy_enabled: proxyEnabled.checked,
      metadata_proxy_port: Number(proxyPort.value),
      respect_episode_group: byId('respect_episode_group').checked,
      reference_priority: byId('priority').value.split(',').filter(Boolean),
      sources: Array.from(sourceList.children, sourceValues),
      numbering_mode: byId('mode').value,
    }
    for (const provider of providers) {
      const clear = 'clear_' + provider + '_key'
      const key = provider + '_api_key'
      config[clear] = byId(clear).checked
      config[key] = config[clear] ? '' : byId(key).value.trim()
    }
    return config
  }

  function snapshot(page) {
    return page === 'config' ? JSON.stringify(readSettings()) : byId('json').value
  }

  function changed(page) {
    return saved.has(page) && saved.get(page) !== snapshot(page)
  }

  function updateProxy() {
    const url = proxyAddress(proxyPort.value)
    const portError = url ? '' : '请输入 1024 到 65535 之间的整数端口。'
    proxyPort.setCustomValidity(portError)
    const missingKey = proxyEnabled.checked && (byId('clear_tmdb_key').checked ||
      (!hasTmdbKey && !byId('tmdb_api_key').value.trim()))
    const keyError = missingKey ? '请先填写或保留插件的 TMDB 密钥，或关闭分季表代理。' : ''
    proxyEnabled.setCustomValidity(keyError)
    byId('proxyError').textContent = portError || keyError
    if (address.value !== url) address.value = url
    byId('selectAddress').disabled = !url
  }

  function updateControls() {
    updateProxy()
    const dirty = [...saved.keys()].filter(changed).map(page => byId(page + 'Tab').textContent)
    byId('dirty').textContent = dirty.length ? dirty.join('、') + '未保存' : ''
    for (const [page, form] of Object.entries(forms)) {
      form.querySelector('fieldset').disabled = busy || form.hidden
      if (page !== 'preview') form.querySelector('[type="submit"]').disabled = loading.has('status') || !changed(page)
    }
    byId('refresh').disabled = busy || loading.has('status')
    byId('sync').disabled = loading.has('status') || changed('config') || !sourceList.querySelector('.active:checked')
    byId('empty').hidden = sourceList.childElementCount !== 0
    byId('mappingEditor').querySelector('fieldset').disabled = busy || !saved.has('rules') || loading.has('rules')
    byId('mappingQuery').querySelector('button').disabled = busy || loading.has('mapping')
    byId('catalogRefresh').disabled = busy || loading.has('catalog')
    byId('historyRefresh').disabled = busy || loading.has('history')
    for (const tab of tabs) tab.disabled = busy
  }

  function history(row) {
    const summary = row.querySelector('.history')
    const source = sourceValues(row)
    const entry = status?.sources?.find(item => item.id === source.id)
    if (!status) {
      summary.textContent = '暂无同步状态'
    } else if (row.dataset.url !== source.url || row.dataset.id !== source.id) {
      summary.textContent = '保存后可同步此来源'
    } else {
      summary.replaceChildren(element('span', entry?.last_sync ? '最近成功 · ' + entry.last_sync : '暂无成功记录'),
        element('span', (entry?.rule_count ?? 0) + ' 条规则'))
      if (entry?.last_error) summary.append(element('span', entry.last_error, 'error'))
    }
  }

  function addSource(source) {
    const row = byId('sourceTemplate').content.firstElementChild.cloneNode(true)
    row.dataset.id = source.id
    row.dataset.url = source.url
    for (const field of ['id', 'name', 'url']) row.querySelector('.' + field).value = source[field]
    row.querySelector('.active').checked = source.enabled
    row.querySelector('.remove').onclick = () => {
      row.remove()
      edited('config')
      byId('add').focus()
    }
    sourceList.append(row)
    history(row)
    return row
  }

  function writeSettings(config) {
    byId('enabled').checked = config.enabled
    byId('auto_enabled').checked = config.auto_enabled
    proxyEnabled.checked = config.metadata_proxy_enabled ?? false
    proxyPort.value = config.metadata_proxy_port ?? 19091
    hasTmdbKey = config.has_tmdb_key === true
    byId('respect_episode_group').checked = config.respect_episode_group ?? true
    byId('mode').value = config.numbering_mode ?? 'auto'
    if (!byId('mode').value) throw new Error('不支持的资源编号方式')
    byId('priority').value = (config.reference_priority ?? ['tvdb', 'bangumi']).join(',')
    if (byId('priority').selectedIndex < 0) throw new Error('不支持的参考顺序')
    for (const provider of providers) {
      const field = byId(provider + '_api_key')
      field.value = ''
      field.disabled = false
      const configured = config['has_' + provider + '_key']
      message(provider + 'State', configured ? '已配置' : '未配置', configured ? 'ok' : '')
      byId('clear_' + provider + '_key').checked = false
    }
    sourceList.replaceChildren()
    for (const source of config.sources ?? []) addSource(source)
  }

  function displayStatus(data) {
    if (typeof data?.hook_available !== 'boolean') throw new Error('缺少宿主挂接状态')
    status = data
    const live = data.metadata_proxy_url
    if (!live) message('proxyStatus', '当前未开启分季表代理。')
    else if (typeof live === 'string' && live === proxyAddress(live.split(':').pop())) {
      message('proxyStatus', '当前已开启 · ' + live, 'ok')
    }
    else message('proxyStatus', '代理状态异常，请检查本机回环地址。', 'error')
    const bar = byId('status')
    bar.className = ''
    bar.replaceChildren(
      element('span', data.enabled ? '插件已启用' : '插件已停用', data.enabled ? 'ok' : ''),
      element('span', data.hook_available ? '宿主支持季集修正' : '宿主暂不支持季集修正', data.hook_available ? '' : 'warn'),
      element('span', data.auto_enabled ? '自动生成分季映射已开启' : '自动生成分季映射已关闭'),
      element('span', data.rule_count + ' 条本地规则'), element('span', '已缓存 ' + data.cached_series + ' 部作品'))
    if (data.last_error) bar.append(element('span', data.last_error, 'error'))
    if (data.pending_series) bar.append(element('span', '正在后台构建 ' + data.pending_series + ' 部作品的映射', 'warn'))
    for (const row of sourceList.children) history(row)
  }

  async function load(page) {
    if (loading.has(page)) return
    loading.add(page)
    const isStatus = page === 'status'
    const note = isStatus ? 'status' : page + 'Load'
    const retry = byId(page + 'Retry')
    if (retry) retry.hidden = true
    message(note, '正在加载…')
    if (isStatus) message('proxyStatus', '正在读取分季表代理状态…')
    updateControls()
    try {
      const data = await request('/' + page)
      if (isStatus) {
        displayStatus(data)
      } else {
        if (page === 'config') writeSettings(data)
        else byId('json').value = JSON.stringify(normalizeRules(data.rules), null, 2)
        saved.set(page, snapshot(page))
        if (page === 'rules') message('mappingSaveMessage', '')
        forms[page].hidden = false
        message(note, '')
      }
    } catch (error) {
      message(note, '加载失败 · ' + error.message, 'error')
      if (page === 'rules') message('mappingSaveMessage', '本地规则加载失败，请到分季规则页重试：' + error.message, 'error')
      if (isStatus) message('proxyStatus', '代理状态读取失败，请刷新状态。', 'error')
      if (retry) retry.hidden = false
    } finally {
      loading.delete(page)
      updateControls()
    }
  }

  function edited(page) {
    message(page + 'Message', '')
    if (page === 'preview') byId('result').hidden = true
    updateControls()
  }

  function activate(page) {
    pendingTab = null
    byId('switchNote').hidden = true
    active = page
    for (const tab of tabs) {
      const target = tab.getAttribute('aria-controls')
      tab.setAttribute('aria-selected', String(target === page))
      tab.tabIndex = target === page ? 0 : -1
      byId(target).hidden = target !== page
    }
    byId(page + 'Tab').focus()
    if (page === 'rules' && !saved.has(page)) load(page)
    if (page === 'history') loadHistory()
  }

  for (const [index, tab] of tabs.entries()) {
    tab.onclick = () => {
      const page = tab.getAttribute('aria-controls')
      if (page === active || !changed(active)) return activate(page)
      pendingTab = page
      byId('switchText').textContent = byId(active + 'Tab').textContent + '尚未保存，切换后草稿仅在当前面板保留。'
      byId('switchNote').hidden = false
      byId('stay').focus()
    }
    tab.onkeydown = event => {
      const keys = { ArrowLeft: index - 1, ArrowRight: index + 1, Home: 0, End: tabs.length - 1 }
      if (!Object.hasOwn(keys, event.key)) return
      event.preventDefault()
      tabs[(keys[event.key] + tabs.length) % tabs.length].click()
    }
  }
  byId('stay').onclick = () => activate(active)
  byId('leave').onclick = () => activate(pendingTab)
  byId('switchNote').onkeydown = event => {
    if (event.key === 'Escape') activate(active)
  }

  async function run(page, progress, task) {
    if (busy) return
    busy = true
    byId('switchNote').hidden = true
    message(page + 'Message', progress)
    updateControls()
    try {
      await task()
    } catch (error) {
      message(page + 'Message', error.message, 'error')
    } finally {
      busy = false
      updateControls()
    }
  }

  async function save(page) {
    if (page === 'config') {
      const config = readSettings()
      validateSources(config.sources)
      const stored = await request('/config', 'PUT', config)
      writeSettings(stored)
    } else {
      const rules = parseRules(byId('json').value)
      await request('/rules', 'PUT', { rules })
      byId('json').value = JSON.stringify(rules, null, 2)
    }
    saved.set(page, snapshot(page))
    byId('result').hidden = true
    message(page + 'Message', page === 'config' ? '设置与来源已保存' : '本地规则已保存', 'ok')
    load('status')
    if (page === 'rules') loadCatalog()
  }

  async function sync() {
    byId('result').hidden = true
    let data
    try {
      data = await request('/sync', 'POST', {})
    } catch (error) {
      // 部分来源失败时后端返回 502，逐项同步记录仍可从状态接口读取。
      load('status')
      throw error
    }
    displayStatus(data)
    const enabled = new Set(readSettings().sources.filter(source => source.enabled).map(source => source.id))
    const failed = data.last_error || data.sources?.some(item => enabled.has(item.id) && item.last_error)
    message('configMessage', failed ? '同步出现错误，请查看来源和运行状态' : '远程规则已同步', failed ? 'error' : 'ok')
  }

  async function preview() {
    byId('result').hidden = true
    const input = previewInput(Object.fromEntries(['tmdb_id', 'season', 'episodes', 'title', 'publish_time']
      .map(key => [key, byId(key).value])))
    try {
      const data = await request('/preview', 'POST', input)
      showPreview(byId('result'), input, data)
      message('previewMessage', '')
    } finally {
      load('status')
    }
  }

  async function viewLoad(key, note, task) {
    if (loading.has(key)) return
    loading.add(key)
    message(note, '正在加载…')
    updateControls()
    try {
      await task()
      message(note, '')
    } catch (error) {
      message(note, error.message, 'error')
    } finally {
      loading.delete(key)
      updateControls()
    }
  }

  function loadCatalog() {
    return viewLoad('catalog', 'catalogMessage', async () => {
      const data = await request('/catalog')
      if (!Array.isArray(data.series)) throw new Error('作品列表格式错误，请刷新重试')
      const options = [], cards = []
      for (const series of data.series) {
        const option = element('option', series.title || '未命名作品')
        option.value = series.tmdb_id
        options.push(option)
        const button = element('button', (series.title || '未命名作品') + ' · ' + series.tmdb_id +
          (series.error ? ' · 构建失败' : series.ready ? ' · 已就绪' : ' · 待构建'))
        button.type = 'button'
        button.onclick = () => {
          if (busy) return
          byId('mappingID').value = series.tmdb_id
          byId('addTmdb').value = series.tmdb_id
          loadMapping()
        }
        cards.push(button)
      }
      byId('seriesOptions').replaceChildren(...options)
      byId('catalogList').replaceChildren(...(cards.length ? cards : [element('p', '暂无已构建作品，输入 TMDB ID 查看或构建映射。')]))
    })
  }

  function loadMapping() {
    return viewLoad('mapping', 'mappingMessage', async () => {
      byId('mappingResult').replaceChildren()
      const id = integer(byId('mappingID').value.trim(), 'TMDB ID', 1)
      byId('addTmdb').value = id
      const series = await request('/mapping?tmdb_id=' + id)
      showSeries(byId('mappingResult'), series)
    })
  }

  function loadHistory() {
    return viewLoad('history', 'historyMessage', async () => {
      const data = await request('/history')
      if (!Array.isArray(data.entries)) throw new Error('处理记录格式错误，请刷新重试')
      showHistory(byId('historyList'), data.entries)
    })
  }

  function readMapping() {
    return mappingInput(Object.fromEntries(Object.entries({ tmdb_id: 'addTmdb', source_season: 'addSourceSeason',
      source_episode: 'addSourceEpisode', season: 'addTargetSeason', episode: 'addTargetEpisode', count: 'addCount' })
      .map(([key, id]) => [key, byId(id).value])))
  }

  byId('mappingEditor').oninput = () => {
    message('mappingSaveMessage', '')
    try {
      const input = readMapping()
      const range = (season, episode) => coordinates({ season, episodes: [episode] }) +
        (input.count > 1 ? ' 至 ' + coordinates({ season, episodes: [episode + input.count - 1] }) : '')
      byId('mappingSummary').textContent = '将保存：' + range(input.source_season, input.source_episode) + ' → ' +
        range(input.season, input.episode) + '，共 ' + input.count + ' 集。'
    } catch (error) {
      byId('mappingSummary').textContent = error.message
    }
  }
  byId('mappingEditor').onsubmit = event => {
    event.preventDefault()
    if (!saved.has('rules')) return
    run('mappingSave', '正在添加并保存全部本地规则…', async () => {
      const input = readMapping()
      const rules = mergeMapping(parseRules(byId('json').value), input)
      await request('/rules', 'PUT', { rules })
      byId('json').value = JSON.stringify(rules, null, 2)
      saved.set('rules', snapshot('rules'))
      message('rulesMessage', '本地规则已保存', 'ok')
      message('mappingSaveMessage', '映射与全部本地规则已保存。实际调用结果请看处理记录。', 'ok')
      byId('result').hidden = true
      byId('mappingID').value = input.tmdb_id
      await loadMapping()
      loadCatalog()
      load('status')
    })
  }
  byId('mappingQuery').onsubmit = event => { event.preventDefault(); if (!busy) loadMapping() }
  byId('catalogRefresh').onclick = loadCatalog
  byId('historyRefresh').onclick = loadHistory

  for (const [page, form] of Object.entries(forms)) {
    form.oninput = event => {
      const row = event.target.closest('.source')
      if (row) history(row)
      edited(page)
    }
    form.onsubmit = event => {
      event.preventDefault()
      if (page === 'preview') run(page, '正在识别…', preview)
      else if (!loading.has('status') && changed(page)) run(page, '正在保存…', () => save(page))
    }
  }
  for (const provider of providers) {
    const clear = byId('clear_' + provider + '_key')
    clear.onchange = () => {
      const field = byId(provider + '_api_key')
      field.disabled = clear.checked
      if (clear.checked) field.value = ''
      edited('config')
    }
  }
  byId('selectAddress').onclick = () => {
    address.focus()
    address.select()
  }
  address.onclick = () => address.select()
  byId('add').onclick = () => {
    const row = addSource({ id: '', name: '', url: '', enabled: true })
    edited('config')
    row.querySelector('.id').focus()
  }
  byId('validate').onclick = () => {
    try {
      const rules = parseRules(byId('json').value)
      const count = Object.keys(rules).length
      const note = count ? '格式正确，共 ' + count + ' 部作品。保存时校验规则内容。' : '空规则将以 {} 保存，清空本地规则。'
      message('rulesMessage', note, count ? 'ok' : 'warn')
    } catch (error) {
      message('rulesMessage', error.message, 'error')
      byId('json').focus()
    }
  }
  byId('sync').onclick = () => run('config', '正在同步…', sync)
  byId('refresh').onclick = () => load('status')
  byId('configRetry').onclick = () => load('config')
  byId('rulesRetry').onclick = () => load('rules')
  // 社区沙箱不允许弹窗或外部导航，保留真实链接以支持右键复制。
  const repository = byId('repository')
  repository.onclick = event => {
    if (window.parent === window) return
    event.preventDefault()
    window.getSelection().selectAllChildren(repository)
    message('copyMessage', '已选中源码地址，请复制后打开。')
  }
  const license = byId('licenseText')
  byId('licenseLink').onclick = event => {
    event.preventDefault()
    const link = event.currentTarget
    if (!license.hasAttribute('src')) license.src = link.href
    license.hidden = !license.hidden
    link.setAttribute('aria-expanded', String(!license.hidden))
    link.textContent = license.hidden ? '阅读 AGPL-3.0 许可证' : '收起 AGPL-3.0 许可证'
  }
  load('status')
  load('config')
  load('rules')
  loadCatalog()
}

if (typeof module !== 'undefined' && module.exports) {
  module.exports = { parseRules, previewInput, proxyAddress, validateSources, showPreview, request,
    mappingInput, mergeMapping, showSeries, showHistory }
} else {
  mount()
}
