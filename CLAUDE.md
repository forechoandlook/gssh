# gssh - CLAUDE.md

## 项目结构

```
cmd/gssh/        - CLI 入口（所有子命令 handleXxx 函数）
cmd/daemon/      - Daemon 进程（监听 127.0.0.1:7272）
internal/
  protocol/      - RPC 协议定义（ExecParams 等 JSON 结构体）
  session/       - SSH Session 管理器（Manager）、execSession、SyncWatch
  config/        - SSH config 解析、.env 文件加载
  portforward/   - 端口转发实现
  client/        - SSH 客户端封装 + SFTP + Sync
  update/        - GitHub Release 检查与二进制更新
pkg/rpc/         - RPC handler（把 daemon 收到的请求转发给 Manager）
skill/gssh/      - use-gssh skill，供 AI agent 使用
```

## 关键约定

**新增 exec 参数**：需要同步改 4 个地方：
1. `internal/protocol/types.go` - ExecParams 结构体加字段
2. `internal/session/manager.go` - execSession 通过 Exec / ExecWithStdin 调用
3. `pkg/rpc/handler.go` - 透传新字段
4. `cmd/gssh/main.go` - handleExec 加 flag + 环境变量 fallback

**exec 与 OpenSSH 对齐**：
- 有命令参数且 stdin 非 TTY：stdin 转发给远端进程（`gssh exec 'cat > f' << 'EOF'`）
- 无命令参数且 stdin 非 TTY：整段当作远端脚本
- `--stdin` / `--file`：读取的是命令本身，不再二次转发
- 默认路径把命令原样交给 sshd（`$SHELL -c`）；不要用 Go `%q` 再包一层
- sudo/su 用 POSIX 单引号包 `/bin/sh -c`；`ExecParams.Stdin` 走 JSON base64
- 单次 RPC 上限 `protocol.MaxRPCMessageSize`（32MB）

**环境变量 fallback 约定**：
- `GSSH_SUDO_PASSWORD` → `--sudo-password`
- `GSSH_SU_PASSWORD` → `--su-password`
- 从 .env 自动加载（优先级：`--env` > 当前目录 `.env` > `~/.gssh/.env`）

**su vs sudo**：su 在非 TTY SSH session 下从 stdin 读密码（`echo 'pass' | su user -c "cmd"`），部分严格 PAM 系统不支持。

**Sync 同步**：
- 算法：MD5 哈希 + 本地缓存（size+mtime 命中则不读文件）
- Manifest：本地和远程各存一份 `.gssh-sync-manifest.json`
- Watch：`fsnotify` 监听本地目录，500ms 防抖触发同步
- `--wait-sync`：exec 等待指定 sync 任务完成后执行

**发布流程**

tag 触发 `.github/workflows/release.yml`：
- 编译 Linux/macOS 的 amd64 与 arm64 二进制对。
- 每个 `gssh-{os}-{arch}.tar.gz` 只包含 `gssh` 与 `gssh-daemon`。
- 二进制注入 tag 版本及短提交号，并直接发布到当前仓库的 GitHub Release。
- daemon 默认每 24 小时检查一次最新 Release，更新后自动重启。

## 常用命令

```bash
go build ./...                    # 编译检查
go test ./...                     # 跑测试
go test -race ./...               # 数据竞争检测
```

## 发版

```bash
git tag vX.Y.Z && git push && git push origin vX.Y.Z
```

每次发版请使用新 tag；已存在的 GitHub Release tag 不会被覆盖。
