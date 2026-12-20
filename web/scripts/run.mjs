import { existsSync, symlinkSync, readFileSync, writeFileSync, mkdirSync } from 'node:fs'
import { resolve, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import { spawnSync } from 'node:child_process'
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const host = resolve(process.env.NEO_HOST_WEB || resolve(root, '../../../moviepilot-neo/neo-subtitle-host/web'))
const modules = resolve(host, 'node_modules')
if (!existsSync(modules)) throw new Error('找不到宿主依赖，请通过 NEO_HOST_WEB 指向已有 web 目录')
if (!existsSync(resolve(root, 'node_modules'))) symlinkSync(modules, resolve(root, 'node_modules'), 'junction')
const local = resolve(root, '.local')
mkdirSync(local, { recursive: true })
const command = process.argv[2] || 'build'
const aliases = { '@host-ui': resolve(host, 'src/design-system'), '@host-tokens': resolve(host, 'src/design-system/tokens.css'), '@': resolve(host, 'src') }
function typecheck() {
  const tsconfig = JSON.parse(readFileSync(resolve(root, 'tsconfig.json'), 'utf8'))
  tsconfig.compilerOptions.baseUrl = root
  tsconfig.compilerOptions.paths = { '@host-ui/*': [aliases['@host-ui'] + '/*'], '@/*': [aliases['@'] + '/*'] }
  tsconfig.include = [resolve(root, 'src'), resolve(root, 'tests')]
  const path = resolve(local, 'tsconfig.json')
  writeFileSync(path, JSON.stringify(tsconfig, null, 2))
  const result = spawnSync(process.execPath, [resolve(modules, 'typescript/bin/tsc'), '--noEmit', '-p', path], { cwd: root, stdio: 'inherit' })
  if (result.error) throw result.error
  if (result.status !== 0) process.exit(result.status || 1)
}
async function config() {
  const [{ default: react }, { default: tailwind }] = await Promise.all([import('@vitejs/plugin-react'), import('@tailwindcss/vite')])
  const sources = {
    name: 'official-ui-sources', enforce: 'pre',
    transform(code, id) {
      const portable = path => path.split(String.fromCharCode(92)).join('/')
      if (portable(id) === portable(resolve(root, 'src/style.css'))) {
        return code + String.fromCharCode(10) + '@source "' + portable(resolve(host, 'src/design-system')) + '";'
      }
    },
  }
  const bridge = { name: 'official-bridge-script', transformIndexHtml: { order: 'post', handler: () => [{ tag: 'script', attrs: { src: '/api/v1/plugin/bridge.js' }, injectTo: 'head' }] } }
  return {
    configFile: false, cacheDir: resolve(local, 'vite'), root: resolve(root, 'ui'), base: './', plugins: [sources, react(), tailwind(), bridge],
    resolve: { alias: aliases, dedupe: ['react', 'react-dom'] },
    build: { outDir: resolve(root, 'dist', 'HyruleSubtitle/ui'), emptyOutDir: true, rollupOptions: { input: resolve(root, 'ui/iframe.html'), output: { entryFileNames: 'assets/[name]-[hash].mjs', chunkFileNames: 'assets/[name]-[hash].mjs', manualChunks: id => id.includes('node_modules') ? 'vendor' : undefined } } },
    server: { fs: { allow: [root, host] } },
  }
}
async function test() {
  const { startVitest } = await import('vitest/node')
  const ctx = await startVitest('test', [], { root, config: false, run: true, environment: 'jsdom', setupFiles: [resolve(root, 'tests/setup.ts')] }, { cacheDir: resolve(local, 'vite-tests'), resolve: (await config()).resolve, esbuild: { jsx: 'automatic' } })
  if (!ctx) throw new Error('测试运行器未启动')
  const failed = ctx.state.getFiles().some(file => file.result?.state === 'fail') || ctx.state.getUnhandledErrors().length > 0
  await ctx.close()
  if (failed) process.exit(1)
}
if (command === 'typecheck' || command === 'check') typecheck()
if (command === 'test' || command === 'check') await test()
if (command === 'build' || command === 'check') {
  const { build } = await import('vite')
  await build(await config())
}
if (command === 'dev') {
  const { createServer } = await import('vite')
  const server = await createServer(await config())
  await server.listen(); server.printUrls()
}
if (!['build', 'typecheck', 'test', 'check', 'dev'].includes(command)) throw new Error('未知命令: ' + command)
