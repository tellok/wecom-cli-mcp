# wecom-cli-mcp

非官方的 WeCom CLI → MCP 适配器。一个镜像提供 stdio 和 Streamable HTTP 两种入口。镜像最终层基于 `scratch`，包含静态 Go 适配器、npm 发布的官方 Linux CLI、CA 证书和许可证；运行镜像没有 shell、Node.js 或 Rust 工具链。

- 镜像：`ghcr.io/tellok/wecom-cli-mcp:v<上游版本>`，Linux amd64 / arm64。
- 通用 MCP 入口按上游实时 schema 工作：`wecom_cli_schema_list` / `wecom_cli_schema_get` 列出或查询接口，`wecom_cli_call` 执行任一已发现的官方业务方法。不维护一份会过时的业务白名单。
- 有独立的常用工具，例如发消息、新建、追加/覆盖编辑、文档搜索/读取和通讯录搜索。发消息先实时匹配近期会话；对外写操作不会自动重试。
- 镜像默认注册全部工具（包括写操作、通用调用和 helper），不提供镜像侧写入开关。注册不等于获得企微授权。需要最小权限时，由 Gateway 严格按工具名放行，**不要**放行通用调用或 helper。
- 支持 schema 定义的 JSON 请求、dry-run、游标分页、限额内嵌文件和官方 helper。鉴权、缓存维护、超限文件与其他原生 CLI 参数仍可通过镜像中的官方程序本地使用，不用把登录/管理命令暴露给 MCP。
- 企微授权、服务端权限与企业管理员审批正常生效。本适配器不绕过授权。官方预编译 CLI 保留其[数据收集行为](https://github.com/WecomTeam/wecom-cli/blob/main/docs/data-collection.md)。

## 接入 Docker MCP Gateway

使用 [Release](https://github.com/tellok/wecom-cli-mcp/releases) 中与镜像同版本的 `wecom-cli.yaml`；下载后，在运行 Gateway 的同一个 Docker daemon 上操作。将下方的 `VERSION` 换成对应的上游版本，例如 `1.3.4`。

```sh
VERSION=1.3.4
IMAGE="ghcr.io/tellok/wecom-cli-mcp:v$VERSION"
docker volume create wecom-cli-mcp-data
docker run --rm -it --mount source=wecom-cli-mcp-data,target=/data \
  --entrypoint /usr/local/bin/wecom-cli "$IMAGE" auth init --no-browser
docker run --rm --mount source=wecom-cli-mcp-data,target=/data \
  --entrypoint /usr/local/bin/wecom-cli "$IMAGE" auth show --status
```

用企微扫终端中的二维码；有自有机器人时，也可以交互使用 `auth init --manual`。不要复制另一个宿主机的 keyring，也不要把 token 放进 catalog 或提交到 Git。命名卷保存凭证、加密密钥和缓存；拥有 Docker 管理权限的人应视同拥有卷内凭据。每个独立身份使用不同卷名，并同步修改 catalog。如果使用短期 Bearer，可以通过 Docker Gateway 的 secrets 机制注入 `WECOM_CLI_ACCESS_TOKEN`，过期需要自行更新。

```sh
mkdir -p "${DOCKER_CONFIG:-$HOME/.docker}/mcp/catalogs"
cp ./wecom-cli.yaml "${DOCKER_CONFIG:-$HOME/.docker}/mcp/catalogs/wecom-cli.yaml"
docker mcp gateway run --catalog wecom-cli.yaml --servers wecom-cli --transport stdio
```

已有自管 Gateway 则添加 catalog 和 server，复用该实例，不需要给适配器开放端口。确认客户端发起 `tools/list` 后再执行有权限的只读调用。生产环境先给 Gateway 配置允许的工具名单；未经筛选的镜像只对可信 Agent 开放。默认使用 stdio，不开端口。

## Streamable HTTP：`/mcp`

同一个镜像传入 `--http` 即启用 Streamable HTTP。侦听 `PORT`（默认 8080），必须配置与企微凭据**不同**的 `WECOM_MCP_HTTP_TOKEN`（至少 32 字符，建议 `openssl rand -hex 32`）。通过 Docker/云平台 secret 传入，不提交到仓库。外部访问必须经 HTTPS；示例只绑定宿主机回环地址。

```sh
# 先把 WECOM_MCP_HTTP_TOKEN 安全地导出到当前 shell
docker run --rm -p 127.0.0.1:8080:8080 \
  -e WECOM_MCP_HTTP_TOKEN --mount source=wecom-cli-mcp-data,target=/data \
  "$IMAGE" --http
```

支持无状态的 JSON POST；不需要 MCP session，不提供独立 SSE GET。客户端用 `Authorization: Bearer <token>`。浏览器 Origin 默认拒绝；需要跨域时可配置一个精确的 `WECOM_MCP_ALLOWED_ORIGIN`。在 OpenWrt Gateway 内可把它配成 `type: remote`，地址为 `https://<你的服务>/mcp`，通过 Gateway 的 secret 注入 Authorization。不要把 HTTP token 当作企微 token。

Cloud Run 这类 HTTP 容器平台可把启动参数设为 `--http`；扫码凭证卷必须持久化，或注入单独管理的 `WECOM_CLI_ACCESS_TOKEN`，否则实例回收后不会保留授权。服务不会自动部署到任何云。

### 多个机器人共用 MCP 服务

HTTP 和 stdio 均支持 `WECOM_MCP_AUTH_MODE`。工具说明标出当前模式，初始化说明和 `wecom_get_skill_guide` 的工具描述介绍三种模式。

| 模式 | 不传企微凭证 | 传入企微凭证 |
| --- | --- | --- |
| `server`（默认） | 服务端授权 | 拒绝 |
| `caller` | 拒绝 | 调用方授权 |
| `hybrid` | 服务端授权 | 调用方授权 |

只有所有调用方都获准使用默认身份时才开启 `hybrid`，保留原授权卷。空值、无效令牌、过期或权限不足均不切换身份。仅允许特定机器人身份的入口应使用 `caller`。

可信客户端为每个 `tools/call` 选择一行，并只用一种传输位置。HTTP 始终另带独立的 `Authorization: Bearer <MCP 服务访问密钥>`。stdio 使用 `params._meta`，HTTP 也可使用该对象代替企微请求头。

| 企微身份 | HTTPS 请求头 | `params._meta` 字符串字段 |
| --- | --- | --- |
| 短期令牌 | `X-WeCom-Access-Token` | `wecom-cli-mcp/access-token` |
| 自有机器人 | `X-WeCom-Bot-ID` 和 `X-WeCom-Bot-Secret` | `wecom-cli-mcp/bot-id` 和 `wecom-cli-mcp/bot-secret` |

令牌传 `WECOM_CLI_ACCESS_TOKEN` 原值，不加 Bearer 前缀，由调用端刷新。机器人模式使用官方 CLI 的 Bot ID 和 Secret，不接受群机器人 webhook key。适配器按官方 [bootstrap.rs](https://github.com/WecomTeam/wecom-cli/blob/main/crates/wecom-cli/src/auth/bootstrap.rs) 在本地签名，仅向固定的 `https://qyapi.weixin.qq.com/cgi-bin/aibot/cli/get_cli_config` 请求一次令牌，超时 8 秒，不跟随重定向。Secret 不进入 CLI 命令行或子进程环境，换得的令牌仅供本次调用。

以下仅展示 stdio 请求中的元数据位置，实际值由可信后端注入。

```json
{"_meta":{"wecom-cli-mcp/bot-id":"<Bot ID>","wecom-cli-mcp/bot-secret":"<Secret>"}}
```

网关必须透传凭证并对请求头和元数据禁用明文日志。先发送空字符串确认收到凭证错误，若字段被丢弃则停止接入，避免以默认身份执行。不要把凭证写入提示词、工具参数或共享客户端的全局请求头。

- `initialize`、`tools/list` 等发现请求不需要企微凭证。工具调用混用两种凭证、跨请求头和元数据拼接、缺项、空值、重复、换取失败，或 caller 模式完全未传凭证时，均返回 HTTP 400 或 JSON-RPC 错误 `-32001`。令牌过期或权限不足时返回 CLI 错误，不回退到服务端身份。
- 同一次调用中的所有 CLI 步骤共用该令牌及临时配置目录，调用结束后清理目录。不同请求不复用登录状态。单实例仍只允许一个工具调用执行，繁忙时返回 HTTP 429。
- 默认模式 `server` 继续使用服务端授权，收到该企微请求头会拒绝请求，防止调用方误用服务端权限。

## 发布

上游在 [npm](https://www.npmjs.com/package/@wecom/cli) 发布 CLI；没有可订阅的 GitHub Release。工作流每天北京时间约 03:27 查 npm 的稳定 `latest`，仅在同名 Release 不存在时构建；amd64/arm64 都在原生 runner 验证 CLI 版本、stdio 与鉴权后的 HTTP 握手后，才合并并发布镜像与 GitHub Release。两个版本标签 `vX.Y.Z` 与 `X.Y.Z` 都指向同一 manifest。构建校验 npm 提供的 SHA-512 integrity。Release 会镜像上游 CHANGELOG.md 中完全匹配的版本章节并附来源；缺失时保留标记，下次检查若已补上则只更新说明，不重建镜像。

本次修订使用 `v1.3.6-mcp.3` 和 `1.3.6-mcp.3`，内置 CLI 仍为 `1.3.6`。原有 `v1.3.6` 和 `1.3.6` 标签保持不变。

适配器改动推送到 `main` 并通过 CI 后，工作流会自动重建当前稳定上游版本，更新同版本的 Release、附件和镜像标签。手动运行也可重建同版本。架构镜像按 digest 上传。

支持手动运行和带 GitHub 写入权限的 `repository_dispatch`（事件名 `wecom-cli-published`），但没有接入上游发布 webhook，因此默认不是实时触发。发送方不能指定包源或版本，工作流仍自行查 npm。CI 不连接企微账号。[GitHub 公共仓库连续 60 天无活动时可能停用定时任务](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule)，可在 Actions 界面重新启用。

适配器 MIT；CLI 版权及 MIT 文本见 `UPSTREAM-LICENSE`，镜像亦包含上游 npm 包自带的许可证。


## 上游工具定义与类型

镜像构建时，流水线在不传入用户凭证的构建环境里，从即将打包的同版本官方 CLI 执行
`schema list` 和逐方法 `schema get`；构建每个架构时均从企微公开的发现服务重新生成，不维护 Agent 编写的方法表。
原有 `wecom_*` 便捷工具和通用入口不变，另提供 `wecom_method_<点号换下划线的官方方法名>`。
逐方法描述来自官方 CLI；提供的请求类型、必填字段、注释及值约束映射到
`inputSchema.properties.arguments`，这些定义用于工具发现。业务参数由官方 CLI 和服务端处理。上传按原有方式传
`files`，用 `@file:文件名` 引用。便捷工具仍按适配器自身的参数语义调用。

为兼容无法处理递归引用或大目录的客户端，`tools/list` 只展开一层请求引用，深层引用保留
类型和说明，省略 `$defs`、`$ref` 和可选的 `outputSchema`。可通过 `wecom_cli_schema_get`
查询完整定义。适配器不按上游 schema 拒绝请求或成功响应。成功的 JSON 对象同时返回
`structuredContent` 和原有文本形式。遇到上游没有发布的字段定义（例如 v1.3.4 的部分
表格和幻灯片方法）只保留真实描述和无字段类型承诺的请求对象，不推测 schema。
适配器会转为内联文本或 Base64 的下载响应不声称符合原生 file-path 响应 schema。
`sheet.cells.get` 的 `include` 支持 `"formula"` 和 `["formula","style"]` 等写法，专用工具和通用调用均将单个字符串转换成单元素数组。适配器仍检查工具参数外层、文件路径与大小，保留 CLI 及业务错误。
本功能不会更改自管 Gateway 的工具白名单；已有白名单下，新增的方法默认不会出现在客户端。

### Official WeCom CLI skills over MCP

Release images bundle the official `skills/` tree from the exact [WeComTeam/wecom-cli](https://github.com/WecomTeam/wecom-cli) release commit for the packaged npm CLI version (MIT; notice in `/licenses/wecom-cli-LICENSE`). For example, npm `1.3.4` uses the upstream release commit [`f9b2815`](https://github.com/WecomTeam/wecom-cli/commit/f9b28151dc8d42f703db624fc9b26723c3c93fc5). The build verifies the commit subject, upstream package version, and license; a future version without a unique matching release commit fails closed rather than taking skill content from branch HEAD. Both image architectures must produce the same skill bundle.

The adapter advertises the [SEP-2640](https://modelcontextprotocol.io/seps/2640-skills-extension) `io.modelcontextprotocol/skills` extension and supports `skills/list`, `skills/get`, and `resources/read` on both transports. The manifest includes each file's original-byte SHA-256 and size and the original skill frontmatter. Each business tool points to the appropriate official skill and asks the agent to read it before use.

For tool-only clients, following [ha-mcp's guide pattern](https://github.com/homeassistant-ai/ha-mcp), call `wecom_get_skill_guide` with no arguments to list the skills, with `{"skill":"wecomcli-message"}` for that skill's `SKILL.md`, or with `{"skill":"wecomcli-doc","file":"references/doc-create.md"}` for a supporting file. This is a read-only documentation fallback, not native activation. It cannot execute skill files, grant permissions, or read arbitrary paths. With a Gateway tool allowlist, explicitly allow this guide tool if your client needs the fallback; adding it does not expose more WeCom operations.
