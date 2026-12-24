# 登录凭据 query 与 form body 兼容

Status: done

<!-- 登录鉴权输入面变更，按 docs/agents/workflow.md 走约束路径。 -->

## Problem Statement

后台创建玩家账号后，客户端把 `login` / `password` 放进 POST form body 时，网关只读
URL query，凭据被静默忽略，请求落进 `default` 分支按来源地址分配 UID。表现为：

```text
发送 login=123（body）  →  userid=1000001
123 账号应绑定 UID      →  1001001
```

用户登进了错误的存档，而且日志没有凭据被丢弃的痕迹。完全不带凭据的旧客户端仍需
保留按来源地址分配的兼容行为，不能改成一律 401。

## Solution

`handleLogin` 统一解析 URL query 与 `application/x-www-form-urlencoded` POST body：

- 同一个 key 上 query 去掉首尾空白后非空时优先，否则回退 body；
- 凭据不全、body 无法解析或字段名为 `user/pass` 等错误形态必须留 warn；
- 免密续登 token 仍只接受 URL query，不扩大鉴权接受面；
- `login=return2` 仍是显式的设备身份兼容路径，不作为“凭据不完整”告警。

## User Stories

1. 作为玩家，我用后台账号登录时必须进入该账号绑定的存档，而不是同 IP 的默认 UID。
2. 作为服主，body 凭据无法解析时，日志必须指出字段名、Content-Type 或体积问题，
   但不能输出密码或 token。
3. 作为旧客户端，完全不带凭据、或显式发送 `login=return2` 时，原有按来源地址分配
   UID 的行为保持不变。
4. 作为安全维护者，我不能因为“凭据可放 body”就让免密续登 token 也接受 body。

## Implementation Decisions

- `internal/gateway/login.go` 在 `handleLogin` 入口调用 `ParseForm`，body 由
  `http.MaxBytesReader` 限制为 8 KiB。
- `loginParam` 对每个 key 独立判断：query 的 TrimSpace 后非空值优先，否则读取
  `r.Form` 中的 body 值。空串和纯空白 query 不遮蔽 body。
- 账号密码凭据只接受 `login` / `password`。`tokenLoginInfo` 保持只读
  `r.URL.Query().Get("token")`，body token 不参与续登。
- query 解析错误与 body 解析错误使用不同文案；query 告警只记录 `query_keys` 和
  `raw_query_len`，不记录原文或取值。
- `login_token.php` 路径跳过 login/password 专用告警，但保留 query 解析错误告警。
- 完全不带凭据字段的旧设备身份请求保持静默；`login=return2` 也保持静默。
- `docs/registration-and-accounts.md` 记录凭据来源优先级、兼容路径和日志边界。

## Testing Decisions

- `game_login_accounts_test.go` 覆盖 query/body 双账号绑定、错密码拒绝、query 优先。
- `login_body_parse_test.go` 覆盖空 query 与纯空白 query 回退 body、chunked、错误
  Content-Type、错误字段名、凭据不完整、query/body 解析错误来源、token body 拒绝。
- 额外回归：
  - token 路径成功续登不产生账号密码假告警，但 `%zz` 仍记录 query 解析告警；
  - query 凭据完整、body 为 JSON 时不误报“凭据不会被采用”；
  - query 解析告警不含 password/raw query 原文；
  - `login=return2` 不误报“凭据不完整”。
- 变异验证：关闭对应分支后，上述用例应分别变红；恢复后通过。
- 验证命令：`go test ./...`、`go vet ./...`、`go build ./...`、
  `go run ./tools/doccheck`。

## Out of Scope

- 不接受 body 中的免密续登 token；
- 不修改登录 XML 响应形状、错误码或字段；
- 不移除无凭据请求的按来源地址分配兼容分支；
- 不支持 `application/json` 中的账号密码；非 form body 只留痕并回退 query/原有路径。

## Further Notes

- `[事实]` 现有客户端与旧部署同时存在 query、form body 和无凭据三种请求形态。
- `[事实]` `ParseForm` 只解析 `application/x-www-form-urlencoded` body；JSON、超限和
  chunked 异常需要单独留痕。
- `[未验证]` 真实客户端发送 body 凭据时的实际 Content-Type 尚未抓包确认。上线前需
  用 HTTP 抓包或临时中间层确认；如果不是 form-urlencoded，body 凭据仍不会生效，但会
  产生明确告警。
