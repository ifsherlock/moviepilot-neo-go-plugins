# 海拉鲁字幕大师

海拉鲁字幕大师是 MoviePilot Neo-Go 的 Go 原生社区插件。它把本地媒体字幕管理、在线匹配和 AI 字幕处理放在同一个媒体工作台中。

## 功能

- 浏览已入库电影和剧集，查看字幕状态、媒体信息和分页列表。
- 上传、匹配、搜索、下载、重命名和管理外挂字幕，并支持批量操作。
- 在线字幕来源包括 SubHD、ASSRT、OpenSubtitles、SubtitleCat 和 SubDL。
- 调轴、格式转换、简繁处理、字幕写回及媒体服务器刷新。
- AI 语音转录和字幕翻译，支持兼容 OpenAI 的接口以及本地 Whisper 模型。
- 接收整理完成事件并自动处理新入库媒体。
- SubHD 下载验证、会话复用和按插件设置生成请求头。

AI 字幕处理已合并在本插件内，不需要单独安装 AI 字幕插件。模型文件按需下载，不包含在安装包中。

## 安装

在 Neo-Go 插件设置中添加社区插件源：

https://raw.githubusercontent.com/ifsherlock/hyrule-subtitle-master/main/registry.json

然后从插件列表安装“海拉鲁字幕大师”。社区源安装会显示 Neo-Go 的权限审批提示；插件需要媒体字幕写入和隔离界面权限。宿主需要 MoviePilot Neo-Go 1.0.8 或更高版本，并且系统提供 ffmpeg 与 ffprobe。

## 开发和打包

插件按 Plugin API v1 运行，插件清单位于仓库根目录。打包使用 Neo-Go 官方 mp-plugin-pack 工具，支持 linux/amd64、linux/arm64、linux/arm/v7 和 darwin/arm64。UI 构建复用 Neo-Go 宿主前端依赖和设计系统。

完整环境和命令见 scripts/README.md。

## 许可

本项目使用 GNU GPL v3。字幕转换表和归档测试夹具保留各自目录中的第三方许可文件。
