# PerfScout

给定基线 A、待查实现 B、一段模糊的性能报告和固定预算，PerfScout 的目标是找到一个让 B 稳定变慢的小型 Go Benchmark。维护者可以拿到实际输入、基准源码和原始样本，在新目录重跑并检查结论。

**当前进度**　M0 已完成实机校准，M1 有随机和局部搜索两个基线。尚未接入模型。详见[架构与 M0 验收](docs/architecture.md)。

## 跑一轮完整实验

Linux、Go 1.26+、Make。构建宿主需要下载 go.mod 锁定的 benchmath 依赖。实测宿主为 Go 1.27.4，下面将被测工具链固定为 Go 1.26.0。首次选择历史工具链时 Go 可能下载它。测量子进程只使用 PATH 中的 go，并关闭自动切换。

```sh
make build
export PATH="$(GOTOOLCHAIN=go1.26.0 go env GOROOT)/bin:$PATH"
go version
d=runs/demo
bin/perfscout start --task tasks/decode/task.json --out "$d"
bin/perfscout probe --run "$d" < tasks/decode/candidate.json
bin/perfscout submit --run "$d" --id c001
bin/perfscout verify --run "$d"
bin/perfscout replay --bundle "$d/bundle" --out runs/demo-replay
```

每次实验与重放都要指定新目录。示例假设第一条候选通过正确性检查。可多次 probe，再提交任何一个本轮已测且等价的 ID，或用 `submit --run "$d" --abstain` 放弃。确认只能执行一次。重放要求匹配的 PerfScout 夹具、工具链及二进制哈希，可从其他目录运行。

### 运行无模型搜索

在上面的工具链环境中，另开一轮。搜索客户端只调用 probe 与 submit。将 random 换成 local 并更换输出目录，即可从同一初始点开始邻域搜索。

```sh
d=runs/random
bin/perfscout start --task tasks/decode/task.json --out "$d"
bin/search --strategy random --seed 42 --budget 8 --run "$d" > "$d/trace.json"
bin/perfscout verify --run "$d"
```

负载是异构 JSON 数组。fields 选择前 1 到 6 个字段，reuse 控制是否复用预置类型指针。每次都检查首轮和连续解码的类型、指针和值。输入由宿主确定性生成。两个策略共用种子打乱的 12 个点，随机组无放回抽样，局部组优先探测高比值点的未测邻居。搜索预算可设为 3 到 12，包含预留的两次缩减。对达到阈值的最高比值候选逐个删除末尾字段，已测点复用记录，新点扣费。未达阈值时放弃。客户端应在新启动的实验上运行，超时由宿主 verify 归档。

### 查看证据

- `events.jsonl` 记录操作和拒绝原因，`cNNN/result.json` 是粗测详情。失败请求也占用次数。默认探索上限为 24 次、180 秒，另设子进程超时。
- `bundle/manifest.json` 固定输入、构建产物和源码哈希、工具版本与判据。提交返回的摘要可在外部保存。同一用户可写的本地目录不提供对抗性隔离。
- `bundle/result.json` 包含命令、耗时、原始数值和判定。正式采样前每端预热一次，再执行 10 轮 ABBA，单进程目标时间 100 ms。放弃或到期无候选时只写结果。
- `bundle/samples/tasks/decode/` 保存正式原始日志。可运行下列命令生成人读表。判定使用 benchmath 未舍入的 p 值。构建或校验失败时先看标准错误和对应日志。

```sh
make benchstat
bin/benchstat "$d/bundle/samples/tasks/decode/A.txt" "$d/bundle/samples/tasks/decode/B.txt"
```

### 对照和测试

任务配置中的 pair 支持 aa（相同二进制）、slow（B 额外执行 json.Valid）、wrong（B 不写结果）和 jsonv2（显式比较 nojsonv2 与 jsonv2）。保持相同的 encoding/json API。旧命令 `bin/perfscout -pair slow -out runs/quick` 仍可在固定记录数组上做粗测。

```sh
make check                  # vet 和单元测试
make smoke                  # 实机对照、并发提交、独立重放
go test -race -tags=integration ./...
```

## 开发路线

| 阶段 | 要回答的问题 | 交付物 |
| --- | --- | --- |
| M0 测量 | 给定固定输入，测出的差异可信吗？ | 单机 Go CLI、等价检查、独立确认和可重放证据包 |
| M1 搜索 | 反馈能否帮助算法更快找到触发条件？ | 随机搜索、单参数邻域搜索、计入预算的样例缩减 |
| M2 智能体 | 同等预算下，Agent 能否提高独立确认率？ | 通用 Agent、可移除的调查指引、逐题对照结果 |
| M3 可选 | 哪些扩展值得保留？ | 按实验结果决定是否加入热点反馈或混合搜索 |

v1 截止 M2。主指标为固定预算内通过独立确认的任务比例，超时和未复现都计入分母。各策略共享输入范围、预算和确认规则。先完成 M0，再开始比较搜索策略。
