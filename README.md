# wecom-cli-mcp

非官方的 WeCom CLI → MCP 适配器，可由 Docker MCP Gateway 按需启动。镜像最终层基于 `scratch`，包含静态 Go 适配器、npm 发布的官方 Linux CLI、CA 证书和许可证；运行镜像没有 shell、Node.js 或 Rust 工具链。

- 镜像：`ghcr.io/tellok/wecom-cli-mcp:v<上游版本>`，Linux amd64 / arm64。
- 默认工具：文档搜索、读取在线文档、通讯录搜索。管理员可显式增加追加文档和导入纯文本。
- 不提供任意 CLI 命令、任意宿主机文件读写、授权管理、群消息或覆盖文档。返回文本与单次输入均有限额，不自动重试写操作。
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
docker mcp gateway run --catalog "$PWD/wecom-cli.yaml" --servers wecom-cli --transport stdio
```

已有自管 Gateway 则添加 catalog 和 server，复用该实例，不需要给适配器开放端口。确认客户端发起 `tools/list` 后再执行有权限的只读调用。若要启用两个写工具，在自己的 catalog 将 `WECOM_MCP_ENABLE_WRITES` 设为 `"1"` 后重新加载；只对可信 Agent 开放。镜像使用 stdio，不是公开 HTTP 服务。

## 发布

上游在 [npm](https://www.npmjs.com/package/@wecom/cli) 发布 CLI；没有可订阅的 GitHub Release。工作流每天北京时间约 03:27 查 npm 的稳定 `latest`，仅在同名 Release 不存在时构建；amd64/arm64 都在原生 runner 验证 CLI 版本和 MCP 握手后，才合并并发布镜像与 GitHub Release。两个版本标签 `vX.Y.Z` 与 `X.Y.Z` 都指向同一 manifest。构建校验 npm 提供的 SHA-512 integrity。

支持手动运行和带 GitHub 写入权限的 `repository_dispatch`（事件名 `wecom-cli-published`），但没有接入上游发布 webhook，因此默认不是实时触发。发送方不能指定包源或版本，工作流仍自行查 npm。CI 不连接企微账号。

适配器 MIT；CLI 版权及 MIT 文本见 `UPSTREAM-LICENSE`，镜像亦包含上游 npm 包自带的许可证。
