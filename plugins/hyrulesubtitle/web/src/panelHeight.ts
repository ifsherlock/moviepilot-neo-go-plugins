import type { MPPluginBridgeClient } from './bridge'

// 文档 scrollHeight 至少等于旧 iframe 高度，只有测量内容根节点才能从长详情页缩回列表。
export function observePanelHeight(root: HTMLElement, bridge: Pick<MPPluginBridgeClient, 'reportHeight'>) {
  const observer = new ResizeObserver(() => {
    const height = Math.ceil(root.getBoundingClientRect().height)
    if (height > 0) bridge.reportHeight(height)
  })
  observer.observe(root)
  return () => observer.disconnect()
}
