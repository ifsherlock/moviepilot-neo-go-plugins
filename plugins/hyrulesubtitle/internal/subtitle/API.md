# 字幕领域 API

导入路径：github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle。
本包不访问宿主、不落盘、不发网络请求。上传层可直接消费 Asset.Content。

## 上传与 ZIP

```go
asset, err := subtitle.Prepare(name, data, subtitle.Options{
    Encoding: "",           // 空值或 auto 自动检测；可指定 gb18030 / big5 / utf-16le 等
    Language: "",           // 空值检测；可指定 chs / cht / chi&eng / chi&jp / chi&kr
    Simplify: true,
    TargetFormat: subtitle.SRT, // 空值保留格式
    FPS: 25,                // 无内置 FPS 的 MicroDVD 输入或 MicroDVD 输出需要
})
assets, err := subtitle.ReadZIP(data, subtitle.ZIPOptions{
    Prepare: opts,
    Limits: subtitle.ZIPLimits{},
})
assets, err = subtitle.ExtractZIP(ctx, data, zipOptions)
pairs, err := subtitle.PairVobSub(assets)
```

- Asset：Name、OriginalName、Format、Language、Content、Season、Episode、Episodes、Bitmap、Encoding、ArchiveIndex。
- Name 是规范扩展名的 basename。OriginalName 保留输入名；ZIP 内为经过安全验证的成员路径。ArchiveIndex 为 ZIP 的原始零起始成员序号，直接 Prepare 为 -1。
- Content：文本为无 BOM 的 UTF-8；Encoding 记录源编码。SUP、IDX、二进制 SUB 保留原字节并复制缓冲区。图片忽略 Encoding/Simplify，拒绝改变 TargetFormat。
- Language：Suffix、Label、Evidence、Chinese、Bilingual。显式选项优先，其次文件名，再看对白；未知为 und。chs/cht 保留简繁，双语沿用 chi&eng、chi&jp、chi&kr。
- Season/Episode 的 0 表示未知；多集使用 Episodes。ZIP 同名条目保留，调用方用 ArchiveIndex 区分，不可按 Name 覆盖。
- ZIPLimits：MaxArchiveBytes、MaxMemberBytes、MaxTotalBytes（int64），MaxMembers、MaxAssets（int）；零值依次为 50MiB、50MiB、80MiB、512、100。文本解码额外受 20MiB 上限约束。所有成员含忽略文件都计入大小/数量并校验 CRC，取消 context 会中断读取。
- 拒绝绝对路径、盘符、父级/当前级路径、空路径片段、Windows 设备名、非法文件名、非 UTF-8 路径和符号链接等特殊文件。
- ExtractZIP/ReadZIP 自动校验 VobSub 双半；PairVobSub 也供多文件直接上传使用，返回 VobSubPair{Index,Data}，两者均为传入 assets 的切片下标。仅同目录、同 stem 的一份 IDX 和一份二进制 SUB 能配对；MicroDVD 文本 SUB 不参与。缺半或重名歧义返回 ErrMissingCompanion。
- RAR/7z 交给接入层外部 unarchiver。外部解包后逐项 Prepare，再对本次完整集合 PairVobSub。

Options 的 JSON 字段为 encoding、language、simplify、target_format、fps。编码在统一解码入口规范化，auto（忽略大小写及首尾空格）归一为空串，所有上传/ZIP/解析路径共用自动检测。

## 命名与匹配

```go
name, err := subtitle.BuildName("Show.S01E02.strm", "chs", subtitle.SRT, true)
// Show.S01E02.chs.default.srt
info := subtitle.DetectEpisode("Season 2/Show.S02E03-E05.chs.srt")
// Season: 2, Episode: 3, Episodes: []int{3,4,5}
target, err := subtitle.MatchTarget(asset, []subtitle.Target{
    {Key: "host-key", Name: "Show.S02E03.mkv", Season: 2, Episode: 3},
})
```

BuildName 只返回 basename，支持 .strm 和常见媒体后缀；现有语言/default 标记会替换。VobSub 两半分别用 VobSubIndex、VobSub，得到相同 stem 的 .idx/.sub。Prepare 不根据 Language 或 Simplify 自动替换名字中的语言标签，最终输出名应统一交给 BuildName。

匹配只接受唯一兼容目标，显式季集冲突返回 ErrNoMatch，跨季或多目标歧义返回 ErrAmbiguousMatch，不按上传顺序补配。多集字幕若匹配多个目标，service 应选择目标后分别写入。

## 文档、转换与字典

```go
doc, err := subtitle.Parse(name, data)
doc, err = subtitle.ParseWithOptions(name, data, subtitle.ParseOptions{Encoding: "big5", FPS: 25})
lang := subtitle.DetectLanguage(name, data)
utf8Text, err := subtitle.NormalizeUTF8(name, data, subtitle.DecodeOptions{})
converted, err := doc.Encode(subtitle.VTT)
converted, err = subtitle.Convert(name, data, subtitle.SRT)
doc = doc.Simplify() // 深拷贝，只改对白；保留 ASS 字体/样式和 VTT 设置
text := subtitle.SimplifyText("繁體字幕")
custom := subtitle.NewSimplifier(charMap, phraseMap) // 最长词组优先，复制词典
text = custom.Text(text)
```

Document：Format、Cues、Header、Footer、Encoding、FrameRate。
Cue：ID、Start/End（time.Duration）、Text、Settings、Fields（ASS 事件字段小写 map）。

SRT、ASS/SSA、VTT、SBV、MicroDVD、SAMI、TTML 和纯文本均有解析及序列化。常见输入扩展名另含 .webvtt、.sami、.dfxp。ASS 同格式保留样式/字体及事件字段，跨格式去展示标签和绘图；VTT 同格式保留 ID、settings、STYLE/REGION/NOTE。转换输出统一 UTF-8。

纯文本每个非空行为一条无时码 Cue，转计时格式前调用 doc.AssignTiming(start,duration,gap)。不猜测每条字幕的播放时间。SAMI 末条有内容时必须有下一条 closing sync；TTML 支持 begin/end/dur、父级相对时间、帧/子帧/tick、br/span 文本，seq 容器和独立时序 span 返回 ErrUnsupportedFormat。MicroDVD 的 FPS 必须来自文件声明或显式选项。

所有主要领域错误均支持 errors.Is。坏时码、坏文本和缺失时间信息明确返回错误；ZIP 的 CRC/取消错误保留原始错误链。

## 依赖与验证

依赖 golang.org/x/text v0.33.0（主线程已加入）；字典来自原插件 Tongwen，许可保留在 data/LICENSE。

Go 1.27：25 项顶层行为测试、go vet、go build 通过。当前测试覆盖率 86.1%；包含前端 JSON 上传选项及 auto 编码、真实 S01E02、ASS 反斜杠换行、.strm 命名、SAMI/TTML 转换、编码、图片保真、VobSub 配对、恶意 ZIP 路径、取消、限额和 CRC。17 个实现文件、4 个测试文件，最大文件 284 行。

本机 golangci-lint 由 Go 1.26 编译，低于项目 Go 1.27，完整 lint 需更新该工具。
