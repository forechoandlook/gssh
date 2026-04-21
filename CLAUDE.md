# gssh - CLAUDE.md

## 项目结构

```
cmd/gssh/        - CLI 入口（所有子命令 handleXxx 函数）
cmd/daemon/      - Daemon 进程（监听 127.0.0.1:7272）
internal/
  protocol/      - RPC 协议定义（ExecParams 等 JSON 结构体）
  session/       - SSH Session 管理器（Manager）、execSudo/execSu/execNormal
  config/        - SSH config 解析、.env 文件加载
  portforward/   - 端口转发实现
  client/        - SSH 客户端封装
pkg/rpc/         - RPC handler（把 daemon 收到的请求转发给 Manager）
npm/             - npm 主包的 JS 文件（bin-wrapper.js 等），workflow 直接 cp
skill/gssh/      - use-gssh skill，供 AI agent 使用
```

## 关键约定

**新增 exec 参数**：需要同步改 4 个地方：
1. `internal/protocol/types.go` - ExecParams 结构体加字段
2. `internal/session/manager.go` - Exec 函数签名 + 实现
3. `pkg/rpc/handler.go` - 透传新字段
4. `cmd/gssh/main.go` - handleExec 加 flag + 环境变量 fallback

**环境变量 fallback 约定**：
- `GSSH_SUDO_PASSWORD` → `--sudo-password`
- `GSSH_SU_PASSWORD` → `--su-password`
- 从 .env 自动加载（优先级：`--env` > 当前目录 `.env` > `~/.gssh/.env`）

**su vs sudo**：su 在非 TTY SSH session 下从 stdin 读密码（`echo 'pass' | su user -c "cmd"`），部分严格 PAM 系统不支持。

## 发布流程

tag 触发 CI（`.github/workflows/publish.yml`）：
- `build` job 编译所有平台，upload-artifact 共享
- `publish-npm` matrix 下载 artifact，发布平台包（`@zzzwy/gssh-{os}-{arch}`）
- `publish-npm-main` 发布主包（从 `npm/` 目录 cp）
- `publish-github` 上传 GitHub Release
- `publish-public-tools` 上传 tar.gz + 同步 docs 到 forechoandlook/public_tools

**npm 认证**：setup-node `registry-url` + `NODE_AUTH_TOKEN: ${{ secrets.NPM_TOKEN }}`（不要手写 .npmrc）

**YAML 注意**：workflow `run: |` 块内不能用 heredoc（`<<EOF`），JSON 的 `{` 在第 0 列会破坏 YAML 解析。改用 `jq -n` 生成 JSON。

## 常用命令

```bash
go build ./...                    # 编译检查
go test ./internal/session/... ./pkg/rpc/...  # 跑测试
ruby -e "require 'yaml'; YAML.load_file('.github/workflows/publish.yml'); puts 'OK'"  # 验证 workflow YAML
```

## 发版

```bash
git tag vX.Y.Z && git push && git push origin vX.Y.Z
```

每次修 workflow 后必须打新 tag，不要重打旧 tag（平台包一旦发布不可覆盖）。
