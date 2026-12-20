# 构建和发布

需要 Go 1.27、Node.js，以及 MoviePilot Neo-Go 仓库的 web 依赖。UI 使用宿主设计系统构建。

先在 Neo-Go 检出中安装 web 依赖，并编译官方打包工具：

    cd /path/to/moviepilot-neo-go/web
    npm ci
    cd ..
    CGO_ENABLED=0 go build -trimpath -o /path/to/mp-plugin-pack ./cmd/mp-plugin-pack

回到本仓库后设置工具、宿主前端和本次 GitHub Release 下载地址：

    export MP_PLUGIN_PACK=/path/to/mp-plugin-pack
    export NEO_HOST_WEB=/path/to/moviepilot-neo-go/web
    export PLUGIN_BASE_URL=https://github.com/ifsherlock/hyrule-subtitle-master/releases/download/v0.2.3
    bash scripts/build.sh

脚本从 go.mod 固定版本下载官方 SDK，在忽略目录 .runtime 中叠加兼容字幕存储接口的插件 SDK 扩展，然后依次运行完整 Go 测试、go vet、UI 类型检查和测试、UI 生产构建、官方清单及进程一致性验收、四架构打包。成功后更新根目录 registry.json，并把发行包写入 dist/。

如果 web/dist/HyruleSubtitle/ui 已由宿主依赖构建好，可传入 --prebuilt-ui 跳过 UI 构建：

    bash scripts/build.sh --prebuilt-ui

registry.json 需要随源码提交；dist 下的 tar.gz 作为同版本 GitHub Release 资产发布。发布包包含 manifest.yaml、Go 二进制和 ui/，不把模型或开发机依赖放进仓库。

GitHub Actions 在推送 v* 标签时会从固定 Neo-Go 提交构建官方打包器，在 Linux 上完成进程一致性验证和多架构打包，并创建同名 Release 上传发行包及 registry.json。

Windows 无法启动 Linux 插件二进制时，可设置 PLUGIN_SKIP_PROCESS=true 跳过本机进程验收；Linux CI 和正式发布不设置该变量，会完整启动并检查插件。
