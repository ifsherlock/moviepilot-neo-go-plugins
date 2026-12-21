import { SectionHeader, Select, SettingRow, Surface, Switch } from '../ui'
import { LANGUAGES, OVERWRITE, type CombinedConfig, type WritePolicy } from '../types'
import { Field } from './Common'
import { ProviderEditor } from './ProviderEditor'
export function HyruleSettings({ value, onChange }: { value: CombinedConfig; onChange: (value: CombinedConfig) => void }) {
  const update = (change: Partial<CombinedConfig>) => onChange({ ...value, ...change })
  return <>
    <Surface className="stack"><SectionHeader title="字幕处理策略" description="目录、存储账号与媒体服务器继续使用宿主现有配置。" />
      <div className="form-grid"><Field label="默认字幕语言">{id => <Select id={id} value={value.language} options={LANGUAGES} onValueChange={language => update({ language })} />}</Field><Field label="同名字幕处理">{id => <Select id={id} value={value.overwrite_policy} options={OVERWRITE} onValueChange={policy => update({ overwrite_policy: policy as WritePolicy })} />}</Field>
      <Field label="自动字幕策略">{id => <Select id={id} value={value.auto_strategy} options={[{ value: 'online_then_ai_source', label: '先在线搜索，未命中再交给 AI' }, { value: 'online_source_only', label: '仅搜索在线字幕' }, { value: 'ai_source_only', label: '仅使用 AI 生成' }]} onValueChange={strategy => update({ auto_strategy: strategy as CombinedConfig['auto_strategy'] })} />}</Field></div>
      <SettingRow title="整理完成后自动找字幕" description="按所选策略为新整理的媒体处理字幕。" control={<Switch aria-label="整理后自动找字幕" checked={value.auto_search_on_transfer} onCheckedChange={auto_search_on_transfer => update({ auto_search_on_transfer })} />} />
      <SettingRow title="繁体字幕转简体" control={<Switch aria-label="繁体字幕转简体" checked={value.simplify} onCheckedChange={simplify => update({ simplify })} />} />
      <SettingRow title="默认字幕标记" description="保存字幕时添加默认字幕标记。" control={<Switch aria-label="默认字幕标记" checked={value.default_subtitle} onCheckedChange={default_subtitle => update({ default_subtitle })} />} />
      <SettingRow title="写入后刷新媒体服务器" description="使用宿主的媒体服务器连接刷新外部字幕。" control={<Switch aria-label="写入后刷新媒体服务器" checked={value.auto_refresh} onCheckedChange={auto_refresh => update({ auto_refresh })} />} />
    </Surface>
    <Surface className="stack"><ProviderEditor providers={value.providers} onChange={providers => update({ providers })} /></Surface>
  </>
}
