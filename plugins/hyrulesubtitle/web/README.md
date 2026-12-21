# 海拉鲁字幕大师前端

海拉鲁字幕大师使用一个 React 应用，包含媒体资源列表、字幕管理和 AI 生成。社区插件页面运行在隔离 iframe 内；业务请求、主题令牌和全站短消息均使用宿主官方 postMessage 桥接，官方设计原语在 iframe 内打包。

## 构建与安装

复用相邻 neo-subtitle-host/web/node_modules，无需安装依赖：

~~~bash
node scripts/run.mjs test
node scripts/run.mjs typecheck
node scripts/run.mjs build
# 一次执行类型检查、测试和生产构建
node scripts/run.mjs check
~~~

通过 NEO_HOST_WEB 可指定已有宿主 web 目录。依赖链接、缓存、日志及构建产物均位于本目录。

唯一发布产物为 dist/HyruleSubtitle/ui/；将整个 ui 目录交给海拉鲁插件打包。入口是 ui/iframe.html，直接加载相对资源。

官方脚本 /api/v1/plugin/bridge.js 由宿主提供。入口先声明透明首帧样式，再加载桥接脚本；获取宿主真实主题后才显示应用，后续主题切换继续同步，无需修改宿主。

## 页面流程

- 首页展示真实资源，使用 72×96 海报、两行片名和紧凑卡片；subtitle_count > 0 时在卡片右上方显示「有字幕」，旧索引字段缺失时不猜测。片名搜索、类型、搜索按钮、刷新和高级目录/队列/设置共用一条工具栏，窄屏自动换行。GET /catalog 的 refreshing、error、indexed_at 均读取顶层字段；后台刷新期间每 4 秒查询，结束自动更新。
- 首页通过 html/body/root/App 的百分比高度链填满 iframe 可用空间，资源区 flex: 1、min-height: 0、overflow: auto，工具栏固定在滚动区外，下方仅资源结果滚动，卡片不会从工具栏上方露出。无需宿主页头偏移、固定高度上限或父窗口 DOM，bridge 自动高度不会随媒体数量增长。
- 点击资源进入季集详情，再查看字幕库存、上传字幕、搜索在线字幕或生成 AI 字幕。高级目录浏览从真实 DirectoryMapping 的媒体库根初始化。
- 右上角插件设置管理所有配置：基础业务开关、唯一侧栏显示开关、自动字幕策略、在线来源、AI 功能、识别/翻译方案、字幕来源及执行参数。使用同一草稿、保存与丢弃入口，关闭未保存表单时提示确认。
- 任务入口包含字幕任务、AI 生成、写入历史；AI 视图可切换生成/模型下载任务与回写通知。首页仅请求状态和资源；设置、操作、任务接口在对应弹窗打开时请求，关闭后停止轮询。

## 媒体与封面缓存

媒体列表与详情复用宿主已有的 React Query 依赖，在当前 iframe 内缓存：15 秒内直接复用，过期保留已有内容并后台更新，闲置 5 分钟清理。搜索条件和页码分别缓存；手动刷新使列表与详情失效，索引刷新期间仍每 4 秒轮询。读取错误可见并可重试，失败不会成为新鲜数据。索引扫描失败时重试会显式触发重新扫描；纯请求失败只重新读取。其他业务读取仍使用原有 hook。

社区插件沙箱不访问 localStorage 或 sessionStorage，也不保存凭据。侧栏离开后如果 iframe 被重建，会重新发轻量 GET，由后端 catalog 快照避免重复扫描。TMDB 封面沿用宿主 mediaImage 映射，并使用宿主公开 /api/v1/system/cache/image 图片缓存；其余来源沿用官方映射，不新增图片代理。

## 接口契约

所有路径由官方 bridge 限定到本插件代理命名空间。

| 用途 | 接口与约定 |
| --- | --- |
| 资源索引 | GET /catalog?query=&type=all\|movie\|tv&page=1&page_size=30；GET /catalog/targets?id=；POST /catalog/refresh |
| 配置 | 唯一 GET/POST /config，返回海拉鲁顶层字段及 ai 分区。ai.profiles 使用 transcription/translation 嵌套配置。保存后重新 GET；密钥不回显，空字符串保留原值，*_configured 标记不写回 |
| 上传预览 | POST /upload，多文件 multipart，media/options 为 JSON；支持字幕文件及 ZIP/RAR/7z。自动编码传空字符串；session_id、asset_id、assets[].media、companion_id 用于预填及 IDX/SUB 配对 |
| 写入字幕 | POST /apply {session_id,assignments,overwrite_policy}；POST /online/apply {candidate,media,language}，均返回异步 Job，只提示入队 |
| 在线搜索 | POST /online/search {query,media,providers}，消费 candidates/errors |
| AI 生成 | POST /ai，方案从 config.ai.profiles 下拉选择；使用来源/语言偏好、翻译/双语策略，callback=true，由内部流程完成字幕回写。matched_external 附 source_subtitle；reuse 附 reuse_job_id |
| 模型 | GET /ai/models?profile_id=&kind=；POST /ai/test_model {profile_id,kind}；POST /ai/models/download {profile_id,model}。本地方案使用 whisper_cpp 及 model_path/binary/threads/word_timestamps。测试和下载使用已保存配置 |
| 任务 | 字幕 GET /jobs，AI GET /ai/jobs，AI 详情 GET /ai/jobs/{id}，取消/重试 POST 对应任务路径加 /cancel 或 /retry。回写通知使用 /ai/jobs?queue=callbacks，详情及控制保留相同 query |
| 库存 | GET /subtitles?path=&storage= 返回 {media,subtitles}；POST /subtitles/delete、/subtitles/default 使用 {media,path,default}，删除前明确确认路径 |
| 历史 | GET /history；POST /restore {id} 恢复首份原始字幕备份 |

覆盖策略仅使用 skip、backup_replace、new_variant。任务进度读取 progress.percent/stage/message，统计读取 status.counts。

AI 生成完成后仍等待本地 ai_completed 写入任务，按 ai:<request_id>:success 或 :failure 精确匹配，真正完成后才刷新库存。在线任务 result.status=waiting_verification 显示“等待人工验证”，不提示下载或写入成功。

操作结果使用官方 bridge.toast 在主站统一位置显示。加载失败使用精炼空态、重试和折叠详情，提取后端 message，不展示原始 JSON。

## 当前集成差异

- /config 已对齐嵌套 ai 及唯一顶层 show_sidebar；缺失 ai 时显示可重试的配置错误。enabled 是总开关，AI 有效启用态为 enabled && ai.enabled，与 /ai/status 一致。默认方案统一使用 ai.default_profile。CPU 线程上限、工作进程数和队列容量只读，需在宿主配置后重启。
- 自动处理入口仅提供顶层 auto_search_on_transfer 和 auto_strategy，不再提供第二个自动处理开关。
- AI 任务、详情、控制、模型及本地 ai_completed 完成关联均已对齐合并后的后端路由和字段。
- SubHD 人工验证的提交、取消和 continuation_job_id 续接 UI 尚未接入；当前仅正确标记等待状态，不收集或记录挑战 Cookie。
- VobSub 成对删除已接入；配对字幕默认标记切换在 UI 中仍未开放，文本字幕默认标记正常可用。

## 验证

交互测试覆盖资源列表/详情/设置、统一配置保存、密钥保留、AI 方案与模型路径、队列详情/控制、上传预填与配对、库存写操作、历史恢复及真实完成判定；首帧主题测试覆盖延迟握手、早到消息、主题切换及失败反馈。当前 71 项测试、类型检查与单 UI 生产构建通过，全部源码文件少于 400 行；真实 Chrome 延迟握手验证浅色/深色首帧透明，主题切换正常。通过 node scripts/run.mjs check 可重新执行全部检查并生成单份 UI。
