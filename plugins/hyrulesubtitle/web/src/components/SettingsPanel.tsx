import { SectionHeader, SettingRow, Surface, Switch, UnsavedChangesBar } from '../ui'
import { LoadError } from './Common'
import { HyruleSettings } from './HyruleSettings'
import { AISettings } from './AISettings'
import type { useConfig } from '../useConfig'
export function SettingsPanel({ config }: { config: ReturnType<typeof useConfig> }) {
  const value = config.draft
  return <div className="stack">
    <LoadError error={config.error} retry={() => void config.refresh()} />
    {!value ? <Surface><p className="muted">{config.loading ? '正在读取插件配置…' : '配置未加载，请重试。'}</p></Surface> : <>
      <fieldset disabled={config.saving} className="stack settings-fieldset">
        <Surface className="stack">
          <SectionHeader title="基础设置" />
          <SettingRow title="启用字幕业务" description="控制手动和自动字幕处理；插件进程由宿主页头管理。" control={<Switch aria-label="启用字幕业务" checked={value.enabled} onCheckedChange={enabled => config.setDraft({ ...value, enabled })} />} />
          <SettingRow title="在侧边栏显示" description="关闭后仍可从插件页面进入，后台字幕任务照常运行。" control={<Switch aria-label="在侧边栏显示" checked={value.show_sidebar} onCheckedChange={show_sidebar => config.setDraft({ ...value, show_sidebar })} />} />
        </Surface>
        <HyruleSettings value={value} onChange={config.setDraft} />
        <AISettings value={value.ai} onChange={ai => config.setDraft({ ...value, ai })} savedIds={config.saved?.ai.profiles.map(profile => profile.id) || []} dirty={config.dirty} />
      </fieldset>
      <UnsavedChangesBar className="settings-save-bar" visible={config.dirty} saving={config.saving} onSave={config.save} onDiscard={config.discard} saveText="保存配置" discardText="放弃修改" />
    </>}
  </div>
}
