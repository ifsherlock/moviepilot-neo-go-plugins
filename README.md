<img src="./icon.png" alt="海拉鲁字幕大师 Neo 图标" width="96" height="96">

# 海拉鲁字幕大师 · MoviePilot Neo-Go

原作者 **ifsherlock** 将自己的 [MoviePilot Python 版海拉鲁字幕大师](https://github.com/ifsherlock/MoviePilot-Plugins/tree/main/plugins.v3/subtitlemanualupload)（`SubtitleManualUpload`）用 Go 移植到 MoviePilot Neo-Go。本项目是独立维护的社区插件，非 MoviePilot、MoviePilot Neo-Go 或 ChineseSubFinder 官方插件。

你可以在同一个工作台里为电影或剧集查找、上传和校准字幕，也可以在媒体入库时自动处理。

## 安装与启用

宿主需要 MoviePilot Neo-Go 1.0.8 或更高版本，并提供 `ffmpeg` 和 `ffprobe` 两个媒体处理工具。

1. 在 Neo-Go 的插件设置中添加以下社区插件源。

   ```text
   https://raw.githubusercontent.com/ifsherlock/hyrule-subtitle-master/main/registry.json
   ```

2. 在插件列表中安装「海拉鲁字幕大师」，按提示确认字幕写入和插件界面等权限，启用插件。
3. 打开「海拉鲁字幕」右上角的「插件设置」，开启「启用字幕业务」。在「在线字幕服务商」中添加并启用需要的来源，按要求填写凭据，点击「保存配置」。

## 主要功能

- **上传与匹配**　在媒体库查看电影和剧集的字幕状态，上传字幕文件或 ZIP、RAR、7z 压缩包，按季集匹配并按视频文件名保存。支持批量处理。
- **在线找字幕**　从 SubHD、射手网 ASSRT、OpenSubtitles、SubtitleCat 和 SubDL 搜索，确认目标媒体和语言后下载并写入。
- **校准与管理**　重命名字幕、调整时间轴、转换格式、繁转简、标记默认字幕。可设置同名文件处理方式，在「队列与历史」查看写入记录或恢复已备份的原字幕。
- **自动处理**　开启「整理完成后自动找字幕」，按策略在线搜索或调用 AI 生成字幕。可在写入后通过宿主已有的连接刷新媒体服务器。
- **AI 字幕**　支持本地语音识别，以及通过兼容 OpenAI 的接口识别语音、翻译字幕和生成双语字幕。无需另装 AI 字幕插件。

## SubHD 验证

搜索字幕前无需做公众号验证。下载时可按提示验证，也可以提前在设置里验证。两个入口都使用已保存的 SubHD 配置。

如果弹窗显示六位数字，在微信搜索公众号「火星研究社」，把数字发给它。收到成功回复后，按下表操作。

| 入口 | 如何操作 | 验证通过后 |
| --- | --- | --- |
| 下载时验证 | 在「在线字幕」搜索 SubHD 并点「下载并写入」。若提示「等待人工验证」，进入「队列与历史」→「字幕任务」→「完成验证」，收到回复后点「我已完成，检查并继续」。 | 继续这次下载并写入字幕。 |
| 设置里主动验证 | 在「插件设置」→「在线字幕服务商」→「SubHD」启用来源并保存配置。点「公众号验证」旁的「开始验证」，授权仍有效时直接显示已验证，否则收到回复后点「检查验证状态」。 | 只确认授权，不下载或写入字幕。后续下载会复用有效会话。 |

会话保存在插件私有数据中，重启后继续复用，有效期由 SubHD 决定。下载时点过「稍后处理」，可从原任务返回验证。验证过期需重新发起下载。若出现图形验证码，填写后点「提交验证码并继续」。若站点要求浏览器验证，点「打开站点验证页面」，按官网提示处理。

## 使用本地语音识别

**插件安装包不含 `whisper-cli`（本地识别程序）和模型文件。** 请在 Neo-Go 宿主环境中预装 `whisper-cli`，确保插件能直接运行它。如果已有可执行文件，在「本地识别高级设置」→「Whisper 程序路径」填写该文件在宿主环境中的绝对路径。「下载模型」只下载模型文件。

1. 在「插件设置」里开启「启用 AI 字幕」，在「AI 处理方案」中添加或编辑方案，把「识别引擎」设为「本地 whisper.cpp」。
2. 选择「语音识别模型」。插件会自动读取磁盘状态，模型名称、状态和下载按钮在同一行。显示「未下载」时直接点「下载模型」，**无需先保存方案**。状态变为「下载中」后，进度会在原处刷新。
3. 显示「已下载」后，点「保存配置」，**当前方案才会使用所选模型**。可点「测试识别」检查本地识别程序能否运行，再到媒体详情点「AI 生成」并选择该方案。

已有 GGML 格式的模型时，可在「本地识别高级设置」→「本地模型路径」填写完整路径并保存。高级设置默认折叠，展开后还可调整识别线程数和词级时间戳。

## 开发与打包

插件使用 Neo-Go 插件接口 v1。官方打包工具 `mp-plugin-pack` 按 [插件清单](./manifest.yaml) 收录根目录的 [icon.png](./icon.png)，并将图标路径写入插件索引。支持 `linux/amd64`、`linux/arm64`、`linux/arm/v7` 和 `darwin/arm64`，构建环境和命令见[打包说明](./scripts/README.md)。

## 来源与许可

[Python 版插件说明](https://github.com/ifsherlock/MoviePilot-Plugins/blob/2d1ca9da2159918cffe79d3188900ef8e4ee0e35/plugins.v3/subtitlemanualupload/README.md#L32)将其来源描述为「脱胎自 ChineseSubFinder」。[原版插件元数据](https://github.com/ifsherlock/MoviePilot-Plugins/blob/2d1ca9da2159918cffe79d3188900ef8e4ee0e35/plugins.v3/subtitlemanualupload/__init__.py#L162-L168)也记录了这段说明、作者和图标地址。

Neo 图标沿用 [Python 版 V2 和 V3 共用的原图](https://github.com/ifsherlock/MoviePilot-Plugins/blob/cd484bfad3f914c030216a487b869e3b82167820/icons/hyrule-subtitle-master.png)，在底部加上了 NEO 像素标识。

本项目采用 [GNU GPL v3](./LICENSE)。字幕转换表和归档测试样本的第三方许可见各自目录。
