# MoviePilot Neo-Go 社区插件

一个插件源，按需安装。各插件独立维护版本、权限和安装包。可安装的版本与平台以 [插件索引](./registry.json) 为准。

| 插件 | 用途 | 发布状态 |
| --- | --- | --- |
| [海拉鲁字幕大师](./plugins/hyrulesubtitle/README.md) | 搜索、上传、校准字幕，自动匹配和写回，支持语音识别与翻译 | 已收录，详见插件索引 |
| [番剧分季修正 · CTMDbA](./plugins/curetmdbanime/README.md) | 将连续集号映射到正确的季和集，可向 Neo 提供修正后的分季表 | 0.1.0 开发中，尚未发布 |

## 添加插件源

在 MoviePilot Neo-Go 的插件设置中添加下面的社区插件源，刷新列表后选择要安装的插件，确认权限并启用。原来使用海拉鲁字幕大师独立仓库地址的用户，请将原地址更新为下方地址。

```text
https://raw.githubusercontent.com/ifsherlock/moviepilot-neo-go-plugins/main/registry.json
```

海拉鲁字幕大师需要宿主提供 `ffmpeg` 和 `ffprobe`。番剧分季修正需要宿主提供 `episode.remap` 季集修正接口，兼容基线为 [Neo-Go 官方提交 751ddf4259ef](https://github.com/4Nest/moviepilot-neo-go/commit/751ddf4259ef1d34c63d10c88025618d9d14a01b)。

## 开发与发布

每个插件位于 `plugins/<目录名>/` 下，由自己的 `manifest.yaml` 声明版本、入口和权限。[构建说明](./scripts/README.md) 包含本地验证、单插件打包和按标签发布的步骤。开发中的源码不会自动加入主分支的插件索引。

## 许可范围

| 目录 | 适用许可 |
| --- | --- |
| 仓库公共脚本、工作流和 `plugins/hyrulesubtitle/` | [GNU GPL v3](./LICENSE) |
| `plugins/curetmdbanime/` | [GNU AGPL v3](./plugins/curetmdbanime/LICENSE)，含 [CureTMDbAnime 上游声明](./plugins/curetmdbanime/internal/curecore/NOTICE) |

第三方组件和素材保留各自的许可与署名，详见各插件说明。
