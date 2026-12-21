import type { MPPluginBridgeClient, PluginBridgeTheme } from './bridge'
type ThemeBridge = Pick<MPPluginBridgeClient, 'getTheme' | 'onThemeChange'>
export function waitForHostTheme(bridge: ThemeBridge, root = document.documentElement): Promise<void> {
  return new Promise((resolve, reject) => {
    let ready = false
    const apply = (theme: PluginBridgeTheme) => {
      // 官方 bridge 已先应用宿主 tokens；这里只同步设计系统选择器并放开首屏。
      root.classList.toggle('light', theme === 'light')
      root.classList.toggle('dark', theme === 'dark')
      root.removeAttribute('data-theme-pending')
      ready = true
      resolve()
    }
    const unsubscribe = bridge.onThemeChange(apply)
    // 主动读取覆盖 ready 消息早于应用模块加载的情况，后续切换仍由官方订阅更新。
    void bridge.getTheme().then(apply, error => {
      if (ready) return
      unsubscribe()
      reject(error)
    })
  })
}
