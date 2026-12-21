# 字幕源接入接口

本包是原生 Go 协议客户端，仅依赖标准库，不读取宿主配置、环境凭据或数据库。协议按原海拉鲁 `online_subtitles/providers/`、`subhd_browser.py` 和 `online/` 实现。主线程负责任务调度、API、候选排序和业务匹配。

导入路径：`github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online`。

## 创建与调用

```go
client, err := online.New(online.Config{
    HTTPClient: pluginHTTPClient, // 可注入 *http.Client 或自定义 Transport
    ASSRT: online.APIConfig{APIKey: settings.ASSRTKey},
    OpenSubtitles: online.OpenSubtitlesConfig{
        APIConfig: online.APIConfig{APIKey: settings.OpenSubtitlesKey},
        Username: settings.OpenSubtitlesUser,
        Password: settings.OpenSubtitlesPassword,
    },
    SubDL: online.SubDLConfig{
        APIConfig: online.APIConfig{APIKey: settings.SubDLKey},
    },
    SubtitleCat: online.SubtitleCatConfig{IncludeTranslations: false},
})
if err != nil {
    return err
}

items, err := client.Search(ctx, online.SubDL, online.Query{
    Keyword: "Series",
    MediaType: "tv",
    IMDBID: "tt1234567",
    Season: 1,
    Episode: 2,
})
if err != nil {
    return err
}
// 检查候选是否满足业务条件后，将选中的 Candidate 原样传入 Download。
if len(items) == 0 {
    return nil
}
file, err := client.Download(ctx, items[0])
```

上例 `settings` 与 `pluginHTTPClient` 由插件显式提供。API Key 为空时允许创建客户端，对应源被调用时返回 `ErrConfiguration`。本包复制注入的 HTTP 客户端并替换其 Cookie jar（Cookie 容器），不会读取或修改调用方的 Cookie；各配置站点的会话按来源隔离。代理应通过插件显式配置的 Transport 注入。

调用接口：

```go
New(Config) (*Client, error)
(*Client).Search(context.Context, string, Query) ([]Candidate, error)
(*Client).Download(context.Context, Candidate) (DownloadResult, error)
(*Client).Challenge(string) (Challenge, bool)
(*Client).Resume(context.Context, string, Verification) (DownloadResult, error)
(*Client).CancelChallenge(string) error
```

`Source` 接口包含 `Search` 与 `Download`，业务服务可直接注入该接口。源标识为 `SubHD`、`ASSRT`、`OpenSubtitles`、`SubtitleCat`、`SubDL`，实际字符串分别为小写源名。

候选字段包括 `provider`、`id`、`title`、`language`、`format`、`download_url`、`season`、`episode`，另有可选的 `page_url`、`translation_source`。`download_url` 可能是源内部标记，应交回 `Download` 解析，不能全部当成可直接请求的 HTTP 地址。缺少季/集证据时保留 0，不用查询目标伪造结果元数据。

## 五个源的行为

| 源 | 搜索 | 下载与凭据 |
| --- | --- | --- |
| ASSRT | `GET /v1/sub/search`，原协议的 q/cnt/pos/is_file/no_muxer/filelist 参数 | 插件 Bearer key；`GET /v1/sub/detail` 获取实际下载地址 |
| OpenSubtitles | `GET /subtitles`，一次查询优先 TMDB ID，其次关键词，再次 IMDb ID；默认语言与原版一致 | 插件 API key 搜索；插件账号登录 `/login` 后 POST `/download` 换取文件地址；并发共享登录令牌，无隐藏重试 |
| SubDL | v1 subtitles API，一次查询优先 IMDb ID、TMDB ID、标题；支持单季/单集和 unpack_files | 仅接受配置的下载来源；API key 只出现在 API 请求；限流后根据 Retry-After/retryAfterSeconds 冷却 |
| SubtitleCat | 解析 `sub-table` 第一列，原语言只取该列声明，不拿其他列的语言统计冒充原语言 | 详情页必须确认原始文件；开启配置后只列出现成简/繁翻译，不自动发起站点翻译 |
| SubHD | `/search/{keyword}`、`/d/{doubanID}` 与 `/a/{id}`；最多读取四个详情候选 | 详情页下载按钮、`/api/sub/prepare-download`、`/down/{sid}`、`/api/sub/down`；需要人工操作时返回挑战 |

`Query` 表示一次查询，多个别名、关键词轮换和最终身份匹配由业务层安排。SubtitleCat/SubDL 对明确冲突的单集元数据做筛选；SubHD/ASSRT 保留可供主线程进一步匹配的整季或未标集候选。

## SubHD 人工验证

`Download` 返回 `*ChallengeError` 时，下载正在等待人工验证。使用 `errors.As` 获取快照，并使用挑战 ID 读取、恢复或取消：

```go
var waiting *online.ChallengeError
file, err := client.Download(ctx, candidate)
if errors.As(err, &waiting) {
    // 将 waiting.Challenge 交给 API 展示，保存 ID 后结束当前请求。
    // 主线程进入等待状态；此处没有后台轮询协程。
}

state, found := client.Challenge(challengeID)
file, err = client.Resume(ctx, challengeID, online.Verification{
    CaptchaCode: userCode,
    // Cookies 仅由外部浏览器适配层传入真实会话，允许省略。
    Cookies: browserCookies,
})
err = client.CancelChallenge(challengeID)
```

挑战的 `kind` 为 `captcha`、`browser` 或 `wechat`，包含实际页面地址、提示、验证码内容或公众号数字。`content` 是不可信的站点内容；SVG 应隔离渲染，不能直接注入业务页面 HTML。本包不包含浏览器、OCR 或验证码破解依赖，采用明确挑战对象交给调用方；浏览器会话只能来自配置站点，不能导入宿主 Cookie。

状态路径为 `waiting -> resuming -> completed / waiting / failed / cancelled / expired`。用户确认本身不会通过验证：恢复后仍须原站实际放行，并下载到非空、非 HTML/JSON 错误页的受限文件，才返回 completed。验证码错误继续保持同一挑战 ID 的 waiting。取消会中止正在恢复的 HTTP 请求，迟到的结果不会改写 cancelled；到期同样终止请求。搜索页遇到浏览器验证时直接返回 `ErrVerificationRequired`，人工挑战状态接口用于下载流程。

挑战默认有效五分钟、最多保留 64 项，状态只在当前客户端内存中；客户端重建后重新调用 `Download` 获取新挑战。公众号状态查询遇到网络错误时保留原数字和截止时间，用户可在有效期内重试；下载失败不会自动重放。等待状态与触发下载的短请求 context 分离；主线程取消任务时应调用 `CancelChallenge`。

## 限制与生命周期

默认单次 HTTP 请求超时 30 秒，元数据最大 4 MiB、单文件最大 50 MiB，可在 Config 显式调整。读取按流截断，未知 Content-Length 的下载同样受限；文件不自动解压。所有请求都使用调用方 context，另有每次请求的超时。文件名会移除路径和危险字符。

本包不启动任务或轮询协程；建议每个插件实例复用一个 Client，插件关闭时取消自己持有的请求 context。若使用插件自建 Transport，其空闲连接生命周期由插件管理。

用 `errors.Is` 判断 `ErrConfiguration`、`ErrAuthentication`、`ErrRateLimited`、`ErrProtocol`、`ErrHTTP`、`ErrTooLarge`、`ErrEmptyDownload`、`ErrInvalidDownload` 等；用 `errors.As` 获取 `*Error` 的来源、HTTP 状态和冷却时间。错误文本不包含请求 URL、密钥或服务器原始正文，底层错误链保留上下文取消和网络原因。

协议测试全部使用本地 mock HTTP 服务或注入 Transport，不消耗真实源配额。

`verification_test.go` 从本包外部使用公开接口覆盖三类人工验证的完整等待/恢复流程，以及取消后迟到成功的竞争；`challenge_test.go` 和 `response_test.go` 覆盖取消、并发恢复互斥、过期中断和容量。定向运行：`go test -run "Test(HumanVerification|Challenge|Resume|SubHD)" -v ./internal/online`。
