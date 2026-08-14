# gssh - SSH Session Manager for Agents

gssh 是一个供 Agent 使用的 SSH Session 管理工具。通过 Go 语言实现，支持多个 SSH 会话管理、命令执行、端口转发和自动重连。

**设计原则：完全非交互、纯脚本化。所有密码和参数通过命令行传递，不支持交互式操作。**

## 特性

- 📋 多个 SSH Session 并发管理与 Session 持久化
- 🔄 基于 MD5 的增量同步（大小+时间戳缓存，未修改文件不读磁盘）
- 🔁 后台 Sync Watch（fsnotify 监听本地变动，自动触发同步）
- 🔗 SSH Config 支持（host alias）
- 💻 命令执行与结果透传（stdout/stderr/exit code）
- 🔀 TCP 端口转发（本地/远程）
- 🔄 断线自动重连
- 🔐 支持密码认证和 SSH 密钥认证
- 🏃 Jump Host（堡垒机）支持
- 📁 SFTP 文件传输支持（上传/下载）
- 🔧 工作流系统（Workflow）- 多步骤自动化
- 📦 .env 文件支持
- ✨ 自动更新功能

## 安装

### 安装二进制文件

```bash
# 下载当前平台的最新 Release 并安装到 ~/.local/bin
curl -fsSL https://raw.githubusercontent.com/forechoandlook/gssh/main/install.sh | bash
```

## 启动服务

```bash
# 启动 gssh daemon（自动启动或手动启动）
gssh-daemon &

# 或使用后台方式
nohup gssh-daemon > /dev/null 2>&1 &
```

daemon 默认每 24 小时检查一次 GitHub Release。发现新版本时会同时更新
`gssh` 与 `gssh-daemon`，然后自动重启自身；可用 `-update-interval=0` 禁用，
或传入例如 `-update-interval=6h` 调整周期。

## 使用方法

### 快速开始

#### 使用 SSH Config（推荐）

```bash
# 添加到 ~/.ssh/config
Host myserver
    HostName example.com
    User admin
    Port 2222
    IdentityFile ~/.ssh/id_rsa

# 直接使用 host alias
gssh connect myserver
gssh sync ./src /var/www/app --name myapp
gssh exec "systemctl status nginx"
```

#### 直接连接

```bash
# 默认密钥认证（自动查找 ~/.ssh/id_ed25519, id_rsa 等默认密钥）
gssh connect -u admin -h 192.168.1.1

# 密码认证
gssh connect -u admin -h 192.168.1.1 -p 22 -P "password"

# 密钥认证（显式指定密钥路径）
gssh connect -u admin -h example.com -i ~/.ssh/id_ed25519
```

### 执行命令

```bash
# 使用默认 session
gssh exec "ls -la"

# 指定 session
gssh exec -s <session_id> "pwd"

# 带超时命令（秒）
gssh exec -t 10 "sleep 5"

# sudo 命令
gssh exec --sudo --sudo-password "password" "systemctl restart nginx"

# sudo 以其他用户运行
gssh exec --sudo --sudo-password "password" --sudo-user "www-data" "whoami"

# su 命令（适用于禁用了 sudo 但有 su 的机器）
gssh exec --su --su-password "password" "whoami"

# 等待 sync 完成后执行
gssh exec --wait-sync myapp "bash deploy.sh"

# 与 ssh host 'cat > /tmp/app.sh' << 'EOF' 相同：命令走参数，heredoc 转发给远端 stdin
gssh exec 'cat > /tmp/app.sh' << 'EOF'
#!/bin/sh
echo hello
EOF

# 无命令参数时，整段 stdin 当作远端脚本
gssh exec << 'EOF'
cd /srv/app
make deploy
EOF
```

### 文件同步（Sync）

```bash
# 单次同步（增量，基于 MD5）
gssh sync ./local_dir /home/user/remote_dir

# 注册后台同步（监听本地变动自动同步）
gssh sync ./src /var/www/app --name myapp

# 列出所有同步任务
gssh sync --list

# 停止同步任务
gssh sync --stop myapp
```

**Sync 工作机制**：
- 首次同步：计算所有文件 MD5，上传全部，保存 manifest
- 后续同步：对比本地缓存（size+mtime 命中则不读文件），只上传 MD5 变化的文件
- manifest 文件：`.gssh-sync-manifest.json`，本地和远程各存一份

### 端口转发

```bash
# 本地端口转发：本地 8080 -> 远程 80
gssh forward -l 8080 -r 80

# 远程端口转发：远程 9000 -> 本地 3000
gssh forward -R -l 9000 -r 3000

# 指定 session
gssh forward -s <session_id> -l 8080 -r 3000

# 列出所有端口转发
gssh forward --list

# 关闭特定端口转发
gssh forward --close <forward_id>
```

### 文件传输（SCP）

```bash
# 上传单个文件
gssh scp -put /path/to/local/file.txt /path/to/remote/file.txt

# 下载单个文件
gssh scp -get /path/to/remote/file.txt /path/to/local/file.txt

# 指定 session
gssh scp -s <session_id> -put /local/file /remote/file
```

### Session 管理

```bash
# 列出所有 session
gssh list

# 设置默认 session
gssh use <session_id>

# 断开 session
gssh disconnect -s <session_id>

# 重连 session
gssh reconnect -s <session_id>
```

### 工作流系统（Workflow）

创建 YAML 工作流文件用于多步骤自动化：

```yaml
# deploy.yaml
name: Deploy Application
steps:
  - name: Extract and build
    exec: "cd /tmp && tar xzf app.tar.gz && ./build.sh"

  - name: Run tests
    exec: "cd /tmp/app && go test ./..."

  - name: Deploy
    exec: "cd /opt && systemctl restart app"
```

执行工作流：

```bash
# 运行工作流
gssh workflow run deploy

# 指定 session
gssh workflow run deploy -s <session_id>
```

### Jump Host（堡垒机）支持

```bash
# 通过 jump host 连接
gssh connect -u user -h target.internal \
  -J jumphost.example.com \
  -JU jumpuser \
  -Ji ~/.ssh/jump_key \
  -i ~/.ssh/target_key

# 或使用 SSH config
gssh connect target-behind-jumphost
```

### 反馈与问题报告

```bash
# 记录反馈（保存到 ~/.gssh/feedback.jsonl）
gssh feedback "daemon 重连后端口转发失效"
gssh feedback --type bug "exec sudo 命令有时挂起"
gssh feedback --type feature "希望支持 SSH 代理"

# 保存反馈并打开 GitHub Issue 页面
gssh feedback --type bug "daemon crash" --open

# 仅打开最新反馈对应的 GitHub Issue 页面
gssh feedback --open
```

### 其他命令

```bash
# 显示版本
gssh -v

# 关闭 daemon
gssh shutdown

# 重启 daemon
gssh restart

# 检查并自动更新
gssh update
```

## 命令行选项

### 全局选项

| 选项          | 说明                                     |
| ------------- | ---------------------------------------- |
| `-socket path` 或 `-addr` | TCP 地址（默认：127.0.0.1:7272）  |
| `-env file`   | 加载 .env 文件                           |
| `-v`          | 显示版本                                 |
| `-h`          | 显示帮助                                 |

### Connect 命令

| 选项          | 说明                                     |
| ------------- | ---------------------------------------- |
| `-u user`     | SSH 用户名                               |
| `-h host`     | 主机地址或 SSH config 中的 host alias   |
| `-p port`     | SSH 端口（默认：22）                     |
| `-P password` | SSH 密码                                 |
| `-i key_path` | SSH 私钥路径                             |
| `-J [user@]host[:port]` | Jump host（堡垒机）          |
| `-JU user`    | Jump host 用户名                         |
| `-JP password`| Jump host 密码                           |
| `-Ji key`     | Jump host 密钥路径                       |

### Exec 命令

| 选项          | 说明                                     |
| ------------- | ---------------------------------------- |
| `-s session_id` | Session ID                              |
| `-t timeout`  | 命令超时时间（秒，0=无限制）             |
| `--sudo`      | 启用 sudo 模式                           |
| `--sudo-password` | sudo 密码                            |
| `--sudo-user` | 以指定用户运行 sudo                      |
| `--sudo-login`| sudo login shell（-i）                   |
| `--su`        | 启用 su 模式（适用于禁用了 sudo 的机器） |
| `--su-password` | su 密码                                |
| `--su-user`   | 切换到指定用户（默认：root）             |
| `--su-login`  | su login shell（su -）                   |
| `--wait-sync name` | 等待指定 sync 任务完成后执行        |
| `--stdin` | 从标准输入读取**命令本身**（不是远端进程的 stdin） |
| `--file path` | 从文件读取完整命令，保留换行和缩进 |

`gssh exec` 对命令行和 stdin 的处理与 OpenSSH 对齐：

- 有命令参数、且本地 stdin 不是 TTY 时，stdin 原样转发给远端进程（`ssh host 'cat > file' << 'EOF'`）
- 没有命令参数、stdin 不是 TTY 时，整段输入当作要执行的脚本
- `--stdin` / `--file` 仍表示「命令来自 stdin/文件」，此时不再二次转发 stdin
- 命令若以 `-` 开头，写成 `gssh exec -- --sudo -t`，避免被当成 flag
- 单次 exec（含转发的 stdin）上限 32MB；更大的文件用 `scp` / `sync`

```bash
# 与 ssh host 'cat > /tmp/app.sh' << 'EOF' 相同
gssh exec -s prod 'cat > /tmp/app.sh' << 'EOF'
#!/bin/sh
echo hello
EOF

# 整段多行脚本作为远端命令
gssh exec -s prod << 'EOF'
cd /srv/app
make test
make deploy
EOF

printf 'cd /srv/app\nmake test\nmake deploy\n' | gssh exec -s prod --stdin
gssh exec -s prod --file ./deploy.sh
```

### Send（透传到远端 tmux）

`send` 将文本原样粘贴到远端现有 tmux pane/window；默认会再发送 Enter。文本在本地编码后传输，因此多行、引号和 shell 元字符不会在传输层被重新解释。

```bash
gssh send -s prod --tmux deploy:0.1 "systemctl restart app"
gssh send -s prod --tmux deploy:0.1 --file ./commands.txt
printf 'tail -f /var/log/app.log\n' | gssh send -s prod --tmux deploy:0.1 --stdin
gssh send -s prod --tmux deploy:0.1 --no-enter "partial command"
```

远端需要已安装 tmux；省略 `--tmux` 时使用 tmux 当前目标。

### Forward 命令

| 选项          | 说明                                     |
| ------------- | ---------------------------------------- |
| `-s session_id` | Session ID                              |
| `-l port`     | 本地端口                                 |
| `-r port`     | 远程端口                                 |
| `-R`          | 远程端口转发模式                         |
| `--list`      | 列出所有转发                             |
| `--close id`  | 关闭指定转发                             |

### SCP 命令

| 选项          | 说明                                     |
| ------------- | ---------------------------------------- |
| `-s session_id` | Session ID                              |
| `-put`        | 上传模式（本地 -> 远程）                 |
| `-get`        | 下载模式（远程 -> 本地）                 |

### Sync 命令

| 选项          | 说明                                     |
| ------------- | ---------------------------------------- |
| `-s session_id` | Session ID                              |
| `--name alias`  | 注册后台同步任务                        |
| `--list`      | 列出所有同步任务                          |
| `--stop alias`| 停止指定同步任务                          |
| `--ignore file`| 忽略文件（.gsshignore 格式）             |

### Workflow 命令

| 选项          | 说明                                     |
| ------------- | ---------------------------------------- |
| `workflow create <name>` | 创建工作流                     |
| `workflow list`          | 列出工作流                     |
| `workflow show <name>`   | 显示工作流详情                 |
| `workflow run <name>`    | 运行工作流                     |
| `workflow edit <name>`   | 编辑工作流                     |
| `workflow delete <name>` | 删除工作流                     |
| `workflow logs <name>`   | 查看工作流日志                 |

### Feedback 命令

| 选项          | 说明                                     |
| ------------- | ---------------------------------------- |
| `--type`      | 反馈类型：bug、feature、general（默认：general） |
| `--open`      | 在浏览器打开 GitHub Issue 页面           |

## 限制与注意事项

### Sudo / Su 限制

- **交互式命令不支持**：`sudo vim`、`sudo less` 等需要 TTY 的命令不支持
- **su PAM 限制**：某些严格 PAM 配置的系统可能要求 su 必须在 TTY 中运行

### Exec 命令限制

- **不支持交互式命令**：vim、less、top、nano 等需要终端的交互式程序无法使用
- **密码暴露**：密码通过命令行传递，在 `ps aux` 等命令中可能可见，请在安全的系统中使用
- **stdin 大小**：exec RPC 上限 32MB（含命令和转发的 stdin）

## 实战例子

### 例子 1：部署应用

```bash
# 创建持久化 session
gssh connect -s prod prod-server

# 注册后台同步
gssh sync ./src /var/www/app --name myapp

# 等待同步完成后执行
gssh exec --wait-sync myapp "bash deploy.sh"

# 验证状态
gssh exec "systemctl status myapp"
```

### 例子 2：批量执行命令

```bash
# 使用 SSH config
gssh connect production-server

# 执行多个检查
gssh exec "free -h"
gssh exec "df -h /"
gssh exec "ps aux | grep myapp"
```

### 例子 3：通过堡垒机连接

```bash
# ~/.ssh/config
Host jumphost
    HostName jump.example.com
    User ops
    IdentityFile ~/.ssh/jump_key

Host internal-server
    HostName 10.0.0.5
    User admin
    IdentityFile ~/.ssh/internal_key
    ProxyJump jumphost

# 连接
gssh connect internal-server
gssh exec "whoami"
```

## 开发

### 运行测试

```bash
go test ./...
```

### 构建项目

```bash
go build ./...
```

### 代码结构

```
cmd/daemon/        - Daemon 主程序（RPC 服务）
cmd/gssh/          - CLI 主程序（命令行入口）
internal/
  client/          - SSH 客户端封装 + SFTP + Sync
  session/         - Session 管理器和 SyncWatch
  portforward/     - 端口转发实现
  protocol/        - RPC 协议定义
  config/          - 配置加载（SSH config, .env 等）
pkg/rpc/           - RPC 请求处理器
```

## 反馈与贡献

遇到问题或有改进建议？可以通过 `gssh feedback` 命令快速上报到 GitHub：

```bash
# 本地记录反馈（自动添加版本、OS 等上下文）
gssh feedback --type bug "你遇到的问题"

# 查看本地反馈记录
cat ~/.gssh/feedback.jsonl | jq

# 上报到 GitHub（打开浏览器）
gssh feedback --open
```

所有反馈会保存到 `~/.gssh/feedback.jsonl`，可随时查看和管理。

## 常见问题

**Q: Daemon 没有启动？**  
A: 检查 daemon 是否运行：`ps aux | grep gssh-daemon`。手动启动：`gssh-daemon &`

**Q: 如何指定非标准 daemon 地址？**  
A: 使用 `-addr` 或 `-socket` 标志：`gssh -addr 127.0.0.1:8888 exec "whoami"`

**Q: 支持 Windows 吗？**  
A: 目前仅支持 macOS 和 Linux。Windows 支持在规划中。

**Q: 如何在 CI/CD 中使用？**  
A: 推荐使用 SSH 密钥认证和 session ID，例如：
```bash
gssh connect -s ci-session -u deploy -h prod.example.com -i ~/.ssh/ci_key
gssh sync ./dist /var/www --name deploy
gssh exec --wait-sync deploy "systemctl restart app"
```

## 许可证

MIT
