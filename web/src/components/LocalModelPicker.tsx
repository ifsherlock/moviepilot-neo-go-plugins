import { useEffect, useRef } from 'react'
import { Download, FlaskConical, RefreshCw } from 'lucide-react'
import { request } from '../api'
import { useAction, useResource } from '../hooks'
import { notify } from '../messages'
import { Badge, Button, InlineNote, ProgressBar, Select } from '../ui'
import type { Endpoint, Job, LocalModel, LocalModelInventory } from '../types'
import { Field } from './Common'

const states = { downloaded: '已下载', missing: '未下载', invalid: '文件无效' }
const modelState = (model: LocalModel) => model.download?.state === 'queued' ? '等待下载' : model.download?.state === 'running' ? '下载中' : states[model.state]
export function LocalModelPicker({ profileId, value, onChange, saved }: { profileId: string; value: Endpoint; onChange: (value: Endpoint) => void; saved: boolean }) {
  const custom = !!value.model_path
  const query = custom && saved ? '?' + new URLSearchParams({ profile_id: profileId }) : ''
  const inventory = useResource(() => request<LocalModelInventory>('/ai/models/local' + query), [query])
  const action = useAction()
  const watched = useRef<string | undefined>(undefined)
  const selected = value.model || 'base'
  const model = inventory.data?.models.find(model => model.id === selected)
  const file = custom ? saved ? inventory.data?.custom : undefined : model
  const job = !custom ? model?.download : undefined
  const downloading = job?.state === 'queued' || job?.state === 'running'
  const activeDownloads = inventory.data?.models.some(model => model.download?.state === 'queued' || model.download?.state === 'running')
  const ready = file?.state === 'downloaded'
  useEffect(() => {
    if (downloading) watched.current = job.id
    if (!activeDownloads || inventory.error) return
    const timer = window.setTimeout(() => void inventory.refresh(), 1500)
    return () => window.clearTimeout(timer)
  }, [activeDownloads, downloading, job, inventory.data, inventory.error, inventory.refresh])
  useEffect(() => {
    if (!job || watched.current !== job.id || downloading) return
    watched.current = undefined
    if (job.state === 'completed' && ready) void notify('success', selected + ' 模型已下载，可以用于语音识别。')
    if (job.state === 'failed') void notify('error', job.error || '模型下载失败，请重试。')
  }, [job, downloading, ready, selected])
  const download = async () => {
    const result = await action.run(async () => {
      const receipt = await request<Job>('/ai/models/download', { model: selected })
      if (!receipt?.id) throw new Error('后端未返回模型下载任务编号')
      return receipt
    }, '已开始下载 ' + selected + '，进度会显示在模型旁边。', 'info')
    if (result.ok) { watched.current = result.data.id; await inventory.refresh() }
  }
  const status = inventory.loading && !inventory.data ? '正在检查' : custom && !saved ? '保存后检查' : downloading ? job.state === 'queued' ? '等待下载' : '下载中' : file ? custom && ready ? '文件已就绪' : states[file.state] : '状态未读取'
  const failed = !ready && !downloading && job?.state === 'failed'
  return <div className="stack compact local-model" role="group" aria-label="本地语音识别模型">
    <div className="local-model-row">
      <Field label={custom ? '模型来源' : '语音识别模型'}>{id => custom
        ? <span id={id}>自定义模型文件</span>
        : <Select id={id} value={selected} disabled={!inventory.data} options={(inventory.data?.models || []).map(model => ({ value: model.id, label: model.id + (model.id === 'base' ? ' · 推荐' : '') + (model.id.endsWith('.en') ? ' · 仅英语' : '') + ' · ' + modelState(model) }))} onValueChange={model => onChange({ ...value, model })} />}</Field>
      <div className="row wrap local-model-actions">
        {(custom || !model) && <Badge tone={ready ? 'ok' : file?.state === 'invalid' ? 'err' : 'neutral'}>{status}</Badge>}
        {!custom && !ready && !downloading && <Button variant="secondary" size="sm" loading={action.busy} disabled={!model || action.busy} onClick={() => void download()}><Download size={14} />{failed || file?.state === 'invalid' ? '重新下载' : '下载模型'}</Button>}
        {ready && <Button variant="ghost" size="sm" disabled={!saved || action.busy} loading={action.busy} onClick={() => void action.run(() => request('/ai/test_model', { profile_id: profileId, kind: 'transcription' }), '语音识别测试成功。')}><FlaskConical size={14} />测试识别</Button>}
        <Button variant="ghost" size="icon-sm" aria-label="刷新模型状态" disabled={inventory.loading} onClick={() => void inventory.refresh()}><RefreshCw size={14} /></Button>
      </div>
    </div>
    {downloading && <div className="stack compact" role="status"><div className="row spread muted"><span>{job.progress.message || '等待模型下载'}</span><span>{job.progress.percent}%</span></div><ProgressBar value={job.progress.percent} /></div>}
    {inventory.error && <InlineNote tone="err">模型状态读取失败：{inventory.error}</InlineNote>}
    {(file?.error || failed) && <InlineNote tone="err">{failed ? job.error || '模型下载失败，请重试。' : file?.error}</InlineNote>}
    <span className="muted">{custom ? '使用下方自定义路径中的 GGML 模型文件。' : !saved ? '下载后保存配置，即可在当前方案中使用所选模型。' : ready ? '当前方案使用此模型；测试识别可检查 Whisper 程序是否正常。' : '选择模型后点击下载；下载完成即可用于当前方案。'}</span>
  </div>
}
