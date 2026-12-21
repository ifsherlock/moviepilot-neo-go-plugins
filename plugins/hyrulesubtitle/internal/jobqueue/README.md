# 集成任务队列

导入路径：`github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue`。只依赖 Go 标准库。

在插件启动时创建一次，把官方 SDK 提供的插件私有数据目录传给 `DataDir`，把插件生命周期 context 传给 `New`。本包自行使用其中的 `jobqueue/` 子目录。

```go
q, err := jobqueue.New(pluginCtx, jobqueue.Config{
    DataDir: pluginDataDir,
    Workers: 2,
    Capacity: 64,
}, handleJob)
if err != nil {
    return err
}

job, err := q.Submit("transcribe", requestID, request)
if err != nil {
    return err
}
// 将 job.ID 返回给调用方，后续使用 Get、List、Cancel、Retry。
```

处理函数的固定签名如下；在函数内解析 `job.Payload`，将业务结果编码为 JSON 返回，并检查每次 `report` 的错误。业务请求和外部操作都使用传入的 `ctx`。

```go
func handleJob(
    ctx context.Context,
    job jobqueue.Job,
    report jobqueue.Reporter,
) (json.RawMessage, error)
```

| 接口 | 行为 |
| --- | --- |
| `Submit(kind, key, payload)` | 先持久化再返回；同一非空 key 始终返回原任务，跨 kind、终态和重启有效；空 key 每次新建 |
| `Get(id)` / `List()` | 返回独立快照；列表按创建时间、ID 升序；关闭后仍能读取 |
| `Cancel(id)` | 先保存 cancelled 再取消执行上下文；重复取消成功；不改变已完成或已失败任务 |
| `Retry(id)` | 仅重排失败或已取消且旧执行已退出的任务；保留 ID/key，清空旧进度、结果和错误 |
| `Close()` | 停止接收、通知处理函数退出、等待全部工作协程并返回持久化错误；可并发及重复调用 |

容量包括排队任务与尚未返回的处理函数；被取消但尚未退出的函数仍占容量。超过容量返回 `ErrQueueFull`；未知 ID 返回 `ErrNotFound`；不满足重试条件返回 `ErrNotRetryable`；关闭后的修改返回 `ErrClosed`。使用 `errors.Is` 判断这些错误。两个数字配置都必须大于零。

任务状态只有 Job 表一个来源，状态常量为 `Queued`、`Running`、`Completed`、`Failed`、`Cancelled`，JSON 值均为小写。所有 JSON 字段使用 snake_case。`Attempt` 初始为 0，每次真正开始处理时加 1；`report` 接受 0 到 100 的整数进度，完成时自动设为 100。

插件停止时调用 `q.Close()` 并处理返回错误，即使插件 context 已取消也应调用。处理函数必须响应 context，不得在处理函数内部调用 `Close()`。关闭会把中断的执行保存为 queued，未开始的任务保持 queued；明确取消过的任务保持 cancelled。重启时恢复这些任务，并把意外中断留下的 running 重新排队。

每个目录只由一个 Queue 实例持有。持久化使用同目录临时文件、文件刷盘和重命名替换；Unix 还会同步目录。进度、取消、重试和执行状态均走同一提交入口。写盘失败会立即停止调度，通过触发操作、后续修改操作及 `Close()` 返回原始错误；异步完成写盘失败时，`Get/List` 保留最后已提交状态。损坏记录会让启动明确失败。

进程崩溃后可能再次执行任务，业务对外产生的副作用应按任务 ID 或业务 key 做幂等处理。终态记录和 key 会保留，清理历史需在队列停止后由插件管理。
