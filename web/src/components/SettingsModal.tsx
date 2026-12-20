import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle, useUnsavedGuard } from '../ui'
import type { useConfig } from '../useConfig'
import { SettingsPanel } from './SettingsPanel'
export function SettingsModal({ open, onOpenChange, config }: { open: boolean; onOpenChange: (open: boolean) => void; config: ReturnType<typeof useConfig> }) {
  const guard = useUnsavedGuard(config.dirty)
  const close = (next: boolean) => {
    if (next) { onOpenChange(true); return }
    if (config.saving) return
    guard.confirmLeave(() => { config.discard(); onOpenChange(false) })
  }
  return <Dialog open={open} onOpenChange={close}><DialogContent size="xl" className="settings-modal" hideClose={config.saving}>
    <DialogHeader><DialogTitle>插件设置</DialogTitle><DialogDescription>海拉鲁字幕大师的配置；密钥留空保留服务端原值。</DialogDescription></DialogHeader>
    <DialogBody><SettingsPanel config={config} /></DialogBody>
    {guard.guardDialog}
  </DialogContent></Dialog>
}
