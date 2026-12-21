# 构建和发布

需要 Go 1.27、Node.js 24，以及固定版本 Neo-Go 的前端依赖和官方打包工具。CI 使用宿主提交 751ddf4259ef1d34c63d10c88025618d9d14a01b。

在 Neo-Go 检出中安装依赖、构建工具：

    npm install --prefix web --no-package-lock --no-audit --no-fund
    CGO_ENABLED=0 go build -trimpath -o /path/to/mp-plugin-pack ./cmd/mp-plugin-pack

回到本仓库，设置工具位置、宿主前端目录和发行资产地址：

    export MP_PLUGIN_PACK=/path/to/mp-plugin-pack
    export NEO_HOST_WEB=/path/to/moviepilot-neo-go/web
    export PLUGIN_BASE_URL=https://github.com/ifsherlock/moviepilot-neo-go-plugins/releases/download/curetmdbanime-v0.1.0
    bash scripts/build.sh --plugin curetmdbanime

不指定插件时扫描全部 plugins/*/manifest.yaml。脚本执行 Go 测试和 go vet、前端检查与构建、官方清单与进程验收，再打包 linux/amd64、linux/arm64、linux/arm/v7、darwin/arm64。字幕插件在临时 staging 中使用兼容 SDK 扩展，其余插件使用未修改的官方 SDK。

产物和合并后的索引写入 dist/，不会覆盖根 registry.json；本地构建不代表已经发布。开发产物、内部计划和本地设置不提交。已有字幕 UI 产物位于 plugins/hyrulesubtitle/web/dist/HyruleSubtitle/ui 时，可用 --prebuilt-ui 跳过前端重建。

正式发布采用独立插件标签，例如 curetmdbanime-v0.1.0 或 hyrulesubtitle-v0.2.6，标签版本必须与对应 manifest 一致：

    bash scripts/build.sh --tag curetmdbanime-v0.1.0

推送标签后，release 工作流在 Linux 上验收所选插件、发布 dist/ 内的安装包和 registry.json，并将合并后的索引更新到 main。未发布的新插件不预先加入根索引。CI 不发布资产，只做验证。

Windows 上官方验收器使用 /tmp 作为模拟宿主目录，字幕插件会拒绝这种缺少盘符的私有会话路径。本地需要检查全部交叉编译产物时可设置 PLUGIN_SKIP_PROCESS=true；Linux CI 和正式发布保持完整进程验收。竞态检测由 Ubuntu CI 运行 CGO_ENABLED=1 go test -race ./plugins/curetmdbanime/...。
