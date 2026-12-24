# 修复拟饵上换装钩断件被拒绝

Status: done

## Problem Statement

换装到拟饵子钩位上的钩是独立 `item` 行（category 12），但它的 `rig_guid`
指向宿主拟饵而不是竿。服务端 `17/9` 断件上报的挂载归属校验
`breakReportMounted` 只认三种直挂关系：

- `part.RigGUID == rod.GUID`；
- 竿实例 f5 快照里的 `cat12` 组件；
- `rig_component` 表里该竿的 `slot12` 行。

换装钩三条都不命中（`rig_guid` 是拟饵、竿 f5 只列了拟饵 `cat17`、
`rig_component` 无 `slot12`），于是被误判 `断件不在该钓组中` 而拒收。
客户端每次满红都正确判定断钩并发 `17/9`，服务端却持续丢弃，玩家看到
力度条满几分钟、钩始终不断，而其它件（拟饵、线、轮）照常断裂。

实机证据：运行库日志在数分钟内连续出现 `17/9 断件处理失败 rod=866274d1
err=断件不在该钓组中`（同一 call 序列上百次）；换装钩 `triple_20009_2`
（`Express Fishing Stinger Triple S2`，强度 6.44kg）实例 `rig_guid` 指向
拟饵 `spinnerbaits_2277`；断件开关确认关闭、客户端 Frida 抓包确认判定与
上报均正常。现象对任意换装钩成立，与钩的具体定义无关。

注意断件链上有**两道**独立归属校验，都在 `gear_damage.go`：
`validateBreakReport`（上报入口）与 `breakComponentTx`（断件执行），
两道都必须放行，否则出现"校验通过但执行失败"。

## Solution

归属校验（最终口径，以当前代码为准）：

- 新增纯函数 `swappedLureHookHost`：按**钩自身 rig_guid** 定位宿主拟饵，
  要求宿主 item 行 `RigGUID == rod.GUID`、且出现在 rod f5 的 cat17 组件里
  （遍历全部，非首个），再核对宿主 f0 钩数组含该钩 GUID。
- `validateBreakReport`：`breakReportMounted` 失败且断件品类为钩时，用该函数
  复核，命中则放行。
- `breakComponentTx`：直挂校验失败且钩 rig_guid 指向拟饵时，在**同一写事务内**
  用 `GetItemByGUIDTx` 重读 rod/钩/宿主重新裁决，不使用任何事务前缓存。
  （早期版本曾在 `BeginTx` 前深扫并把结果缓存成布尔值，因过期投影可跨竿误删，
  已废弃，见下方"归属判定边界修复"。）
- 先判直挂，仅当直挂未命中且钩 rig_guid 指向拟饵时才复核子钩归属，
  避免无关拟饵的钩位投影异常阻断直挂钩断件。
- 校验通过后沿用既有断件裁决：钩作为独立终端件销毁，不伤拟饵、竿、线、轮。

### 幽灵钩残留（断件路径激活后的续修）

打通换装钩断件后暴露第二处缺口：原 `breakComponentTx` 沿用直挂钩清理，
只删 item 行并重建竿 f5，没清宿主拟饵侧的 f0 钩数组和 `lure_hook_positions`
KV。当次下发竿树不含钩、表现正常，但任何重新 `ItemToTree(lure)` 的场景
（重登 / 切场景 / 4/5 / 14/2）都会把已删钩重新投影出来，
`lureActiveHookGUID` 也指向它，补饵/换钩可能被引向不存在的钩。
实机表现：炸钩后拟饵仍在，需再炸一次才消失。

- 新增 `detachBrokenLureHookTx`（`lure_hooks.go`）：断钩事务内、删除钩 item 行
  **之前**，从宿主拟饵 f0 钩数组摘掉该钩对象，同步清钩位 KV、
  重算活动钩下标、更新 `bait_hook` 关联与 `rig_component` 幽灵行。
  复用 `lureHookRemoveCommit` 的清理序列但**不退包**（钩已随断件销毁）。
  直挂竿的钩 `rig_guid` 不是拟饵，不会被识别为换装钩。
- 未采用"投影时按 item 行存在性过滤"的单项方案：那只遮住显示，
  KV 与 `lureActiveHookGUID` 仍指向已删钩，补饵/换钩依旧可能拒。

### 归属判定边界修复（P1-1 / P2-1 / P2-2 / P2-3）

以下四项是**已废弃的第一版方案**（`mountedLureGUID` 投影优先、只取首个
cat17 + 事务前缓存 `hookInRodTree` 覆盖事务内校验）暴露的缺陷与修复；
当前实现以本节 Solution 的"事务内重读"口径为准：

- **P1-1 跨竿误删**：过期投影把宿主拟饵的 `rig_component.rig_guid` 改指 B 竿，
  B 竿竟能通过校验并删掉 A 竿的钩。改为：归属判定按**钩自身 rig_guid** 定位
  宿主，并要求宿主 item 行 `RigGUID == rod.GUID`、出现在 rod f5 的 cat17 里；
  执行阶段在**同一写事务内**用 `GetItemByGUIDTx` 重读 rod/钩/宿主重新裁决，
  不再用事务前缓存覆盖（新建纯函数 `swappedLureHookHost`）。
- **P2-2 非首个拟饵**：`mountedLureGUID` 只取首个 cat17，双拟饵钓组第二枚上的
  换装钩被误拒。改为遍历竿 f5 **全部** cat17 组件核对宿主。
- **P2-1 误摘其它拟饵**：断换装子钩时钩不在竿 f5 的 cat12，`hooks` 为空使
  `singleHook` 误为真，把每枚"映射到不存在钩"的完好拟饵当钩上饵摘回背包。
  改为断换装钩时禁用单钩推断（`singleHook := hostLureGUID=="" && len(hooks)<=1`），
  只认精确映射到断钩的饵；活动钩映射由 `detachBrokenLureHookTx` 按新活动钩重算。
- **P2-3 无关拟饵异常阻断直挂钩**：执行阶段曾对**所有**钩先构建拟饵树，某枚
  无关拟饵 `lure_hook_positions` 容量不符就抛错，直挂钩断件被阻断。改为**先判
  直挂**，只有直挂未命中且钩 rig_guid 指向拟饵时才复核子钩归属。

### 回包树同步（钩断后仍可拉鱼 / 拉上来鱼消失）

断件归属打通后实机再暴露一处：换装钩断裂后客户端仍能继续搏鱼，收上来鱼却
消失；进钓组页显示"正常"，换饵后才看到钩断。根因是**回包没带宿主拟饵的
新树**：换装钩不在竿 f5 的 cat12 里，断钩后竿树内容不变，而
`buildFightItemsForGear(full=true)` 只推竿树+线树、不含拟饵树，
`UpdatedTrees` 也只有竿 GUID。客户端本地钩组实例仍带着已断钩，搏鱼状态机
不结束；服务端会话已被 `applyGearBreakState` 清空，客户端迟来的结算找不到
`Pending` → 鱼消失。直挂钩无此问题，因为它断时竿 f5 的 cat12 组件消失、
竿树变化被推送。

- `gearBreakOutcome` 新增 `HostLureGUID`，`breakComponentTx` 断换装钩时记录宿主。
- `breakComponentTx` 把宿主拟饵 GUID 加入 `updated`，使其清理后的树
  （f0 钩数组已空）随 11028 更新段下发；`pushGearBreakVisuals` 也把它加入
  4/22 同步列表，搏鱼中的钩组实例即时刷新。
- 纯服务端状态与库表清理不变；仅补齐推送给客户端的新树。

### 协议变更与停搏鱼信号（11028.f0）

补了回包树后显示正确，但搏鱼仍停不下来。本改动**变更了 11028 的协议语义**：

- **11028 字段 0（f0，断线标志）**：钩断裂时由 `0` 改为 `1`。对**直挂钩与
  换装钩**的断件都生效（两者断钩都走 `StopFight` 置位）。报文形状、命令号、
  其余字段（f1 断件 GUID / f3 更新树 / f4 移除列表）不变；f0 在服务端只用于
  让客户端复位渔具、终止搏鱼状态机，不进 `LineBroken` 计数/跑鱼文案/线长口径。
- 补判回声（迟到的 17/9）的 11028.f1 以补判时记录的真实断件 GUID
  （`backfillBreakGUID`）为准，不再回客户端上报的 GUID；f0 同时回带
  `StopFight` 与 `LineBroken` 两个来源，保证断钩/断主线的回声与首次响应一致。

- `gearBreakOutcome` 新增 `StopFight`，**只控制回包 f0**，与 `LineBroken` 分离
  （服务端计数/跑鱼文案/线长口径完全不变），避免把钩断记成断线。
- 断钩**一律**置 `StopFight=true`（f0=1 → 客户端停搏鱼），不区分单钩/多钩/
  多拟饵：断钩即 f0=1 + 服务端清鱼，保持"客户端停、服务端清"一致。
- 装备层其余钩位不受影响（`TestMarineArmBreakOneHookKeepsOthers` 断言断一颗
  后其余 3 个钩位仍完好）。
- 客户端停搏鱼文案由 category 决定（钩 cat12 → `kItemState_HookBroken`），
  与 f0 解耦，故置 f0=1 不会把钩断播成断线。

**协议依据与验证边界**（如实区分证据等级，见 Testing Decisions 与"未验证"）：

- 客户端基线 **4.0.25034**（仓库多处协议分析文档确认）：11028 移除列表、
  17/9 上报件类别有该版本的既有实测来源（见 `rig-break-outcome` spec）。
- f0 → 停搏鱼的因果来自**静态逆向**（IDA 反编译 17/9 成功回调读 11028 响应
  对象偏移 `+0x38` 决定是否调渔具复位 `lklhemjaeij`），**未做 11028 回包的
  实包逐字段抓包比对**。
- 端到端**实机已验证**：单钩、多钩、多拟饵断钩后搏鱼均正确终止，鱼不再
  "拉上来消失"，钓组页正确显示钩断。

### 关于多钩方案的取舍（已回退）

曾尝试多钩断一颗时保留鱼（`MultiHookKeepFight`，f0=0、不清鱼），实机搏鱼
仍不自动结束（用户："依旧还在博鱼"）。最终回退该方案：删除字段、
`rigHasHooksRemaining`、相关 handler 分支与单测，统一走 f0=1 + 清鱼。

### 停搏鱼收尾的三个边界（审查续修）

- **P2-1 迟到额外鱼状态帧**：`applyGearBreakState` 的非 KeepFight 分支原先只清
  Pending/CastActive/Hooked/Resolved，没清多钩队列的 `Extra`/`HoldMulti`。断钩
  后（f0=1、Pending=nil、Resolved=true）迟到的 14/12 f0=6 仍能按 GUID 认领
  Extra 鱼、把 `HookConfirmed` 改成 true。现在同一把锁内一并 `Extra=nil`、
  `HoldMulti=false`，与 Pending 清理原子；炸轮 KeepFight 分支不动。
- **P2-2 补判回声丢 f0 / 指错件**：开启 `server_break_backfill=1` 时，14/8 先
  补判断钩（StopFight=true、f0=1）后，迟到的 17/9 是同一物理事件回声，原路径
  只用 BrokenGUID 构造回包 → f0=0，客户端继续搏鱼；上报 GUID 与真实断件不一致
  时 f1 还会指错部件。现补判时在 `fightReelWear` 存
  `backfillBreakGUID`/`backfillStopFight`/`backfillLineBroken`：回声帧以记录
  GUID 为 f1（客户端上报 GUID 只记差异日志），并同时回带 StopFight 与
  LineBroken 两个 f0 来源；已结算待入护窗口（settledPending）保持原处理。
- **P2-3 断活动钩丢宿主 bait_hook 映射**：`detachHookBaitsTx` 第一轮摘饵已跳过
  宿主，但第二轮的"指向断钩映射作废"循环没跳过，先删了宿主 `bait_hook:<lure>`，
  随后 `syncLureBaitHookTx` 的 UPDATE 命中 0 行 → 断活动钩后映射丢失。现第二轮
  也跳过宿主，统一由 `syncLureBaitHookTx` 按新活动钩更新（仍有钩）或删除
  （断最后一钩）。`detachBrokenLureHookTx` 的无钩数组 / 钩已不在 f0 等幂等
  路径也不再静默返回，统一清过期投影并把 `bait_hook` 收敛回当前活动钩。
  新增 `swapped_lure_hook_followup_test.go` 覆盖上述边界。

## Testing Decisions

- 新增 `swapped_lure_hook_break_test.go`：用 `spin_10001_S60MH` +
  `spinnerbaits_1244` + `triple_20569` 复刻"拟饵挂竿、独立钩换装到子钩位"。
  先断言直挂校验确实落空（确保覆盖目标 bug），再断言校验通过、
  断件执行销毁钩且拟饵与竿不受损。
- 幽灵钩回归断言：断钩后重新 `ItemToTree(lure)` 的 GUID 集合不含已删钩、
  `lureActiveHookGUID` 不再指向它、`lure_hook_positions` KV 不残留其 GUID。
  该断言在关闭 `detachBrokenLureHookTx` 调用时确实失败，确认能捕获 bug。
- 宿主动作断言：断钩后宿主拟饵 `container=="rig"`、`rig_guid==rod.GUID`、
  竿 f5 仍含 cat17 拟饵、`RemovedGUIDs` 只含断钩。
- 回包树同步断言：`outcome.HostLureGUID==宿主拟饵`、且 `UpdatedTrees` 含该
  拟饵的新树、树中不含已断钩 GUID。该断言在移除宿主拟饵注入时确实失败
  （roots 只剩竿 GUID），确认能捕获"钩断后仍可拉鱼"的 bug。
- 停搏鱼断言：单钩与多钩断后 `outcome.StopFight==true` 且 `buildGearBreakResult`
  的 f0 非0。`TestMarineArmBreakOneHookKeepsOthers` 断言多钩断一颗也 `StopFight==true`
  （其余钩位仍完好）。禁用 StopFight 设置时单钩用例确实失败，确认能捕获
  "钩断搏鱼停不下来"的 bug。
- 多拟饵断言：`TestSwappedHookOnSecondLureIsAccepted` 对双拟饵钓组里任意一枚
  拟饵上的换装钩（含非首个 326 槽）断件都断言 `StopFight==true` 且 11028 f0 非0，
  确保多拟饵场景断钩也停搏鱼。
- 更新 `TestHookBreakDetachesComponentKeepsRod`：钩断时 f0 期望由 0 改为 1
  （停搏鱼信号），原先的 f0=0 正是停不下来的错误行为。
- 新增 `swapped_lure_hook_edge_test.go` 覆盖四个边界：P2-2 双拟饵第二枚钩断件
  通过；P2-1 断非活动换装钩后两枚拟饵仍挂竿、活动钩与 `bait_hook` 映射完好、
  `RemovedGUIDs` 不含拟饵；P1-1 过期投影跨竿断件被拒、A 竿钩不被删；P2-3 无关
  拟饵钩位容量异常不阻断直挂钩断件。四个测试在回退到修复前代码时全部精确失败。
- 保留 `embedded-hook-break`（拟饵出厂内嵌钩）用例通过，区分内嵌钩与换装钩。
- 保留 `TestInvalidBreakReportPreservesCatchAndEquipment` 的全部边界用例，
  特别是 `wrong projection slot`：错挂到浮漂槽的钩必须仍被拒绝。
- 新增 `swapped_lure_hook_followup_test.go` 覆盖停搏鱼收尾三边界：迟到 14/12
  额外鱼帧被忽略、补判回声带回 f0=1、断活动钩后 bait_hook 同步到新活动钩且
  断最后一钩映射消失。三处修复逐一禁用后测试精确失败，确认非空断言。
- 续修三项另有断言：`TestBackfillEchoCarriesStopFight` 用与补判记录不同的上报
  GUID 断言回声 f1 以记录为准；`TestBackfillLineBreakEchoCarriesLineBrokenF0`
  覆盖补判断主线时回声 f0=1；`TestDetachBrokenLureHookSyncsMappingWhenHookMissingFromF0`
  覆盖钩不在 f0 的早退路径仍把 bait_hook 收敛回活动钩。
- **回归结果**：
  - 单钩换装钩断件 `TestSwappedLureHookBreakIsAccepted` PASS；
  - 多钩断一颗 `TestMarineArmBreakOneHookKeepsOthers` PASS（其余钩位完好、f0=1）；
  - 多拟饵断任意一枚的钩 `TestSwappedHookOnSecondLureIsAccepted`（first/second）PASS；
  - 归属边界 P1-1/P2-1/P2-2/P2-3 四项 PASS；停搏鱼收尾三边界 + 续修三项断言 PASS。
  - 关键断言均做过"禁用修复→精确失败"的有效性验证。
- 门禁：`go build ./...`、`go vet ./internal/gameserver/` 通过；
  本次续修按用户要求只跑定向回归（上列用例全 PASS），未重跑全量；
  此前全量 `go test ./... -count=1 -parallel 1` 通过（约 9m）——唯一一次
  `TestAddToStackConcurrent` 的 `context deadline exceeded` 为并发抢内存库槽位
  抖动，单独重跑 PASS，与本次改动无关。

## Out of Scope

- 不改变客户端断件触发条件、钩强度公式或断件概率。
- 不改变钩的 category、rig_guid 语义或装配流程。
- 不调整钓具助手"满红不爆"开关（本次故障与该开关无关）。
- 不改变拟饵出厂钩的既有断件路径。

## 验证边界与未实测项

- **客户端版本**：协议目标 4.0.25034；11028 移除列表、17/9 件类别沿用该
  版本的既有实测依据。**11028.f0 由 0 改 1 能让客户端停搏鱼**这一因果来自
  IDA 静态逆向 + 端到端实机结果，**未做 11028 回包的实包逐字段抓包比对**。
- **实机已验证**：单钩/多钩/多拟饵断钩后搏鱼正确终止、鱼不再"拉上来消失"、
  钓组页正确显示钩断；换装钩满红持续不炸的问题消失。
