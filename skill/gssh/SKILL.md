---
name: use-gssh
description: "Manage SSH sessions with gssh CLI for agents"
allowed-tools: Read, Write, Glob, Grep, Bash
version: 3.2.0
---
完全非交互、纯脚本化。所有密码和参数通过命令行或环境变量传递。

## 安装 / 更新

```bash
curl -fsSL https://raw.githubusercontent.com/forechoandlook/gssh/main/install.sh | bash
gssh update   # 立即检查并更新
```

## 启动 daemon

```bash
gssh-daemon &          # 直接后台；默认每 24 小时自动检查更新
pm2 start gssh-daemon --name gssh  # 推荐
```

## 连接

```bash
gssh connect my_alias                      # SSH config 别名（推荐）
gssh connect -u user -h host -P "pass"     # 密码
gssh connect -u user -h host -i ~/.ssh/id_ed25519  # 密钥
gssh use <session_id> --save prod          # 保存为别名
gssh use prod                              # 切换到别名
gssh reconnect prod                        # 保存的别名也可直接重连
```

## 环境变量（.env 文件）

```bash
# .env 文件示例（gssh 自动加载当前目录的 .env）
GSSH_SUDO_PASSWORD=mypassword   # sudo 密码，--sudo 时自动读取
GSSH_SU_PASSWORD=mypassword     # su 密码，--su 时自动读取
```

优先级：`--env file` > 当前目录 `.env` > `~/.gssh/.env`

## 执行命令

```bash
gssh exec "ls -la"
gssh exec -s prod "pwd"           # 指定会话别名
gssh exec -t 10 "sleep 5"        # 超时（秒）
gssh exec "nohup app > /dev/null 2>&1 &"  # 后台运行

# sudo（从 .env 自动读取 GSSH_SUDO_PASSWORD）
gssh exec --sudo "systemctl restart nginx"
gssh exec --sudo --sudo-user "www-data" "whoami"
gssh exec --sudo --sudo-login "whoami"   # login shell

# su（适用于禁用了 sudo 的机器，从 .env 自动读取 GSSH_SU_PASSWORD）
gssh exec --su "whoami"
gssh exec --su --su-user "www-data" "whoami"
gssh exec --su --su-login "whoami"       # su - login shell

# 等待 sync 完成后执行
gssh exec --wait-sync myapp "bash deploy.sh"

# 与 ssh host 'cat > /tmp/file' << 'EOF' 相同：命令是 cat，heredoc 是远端 stdin
gssh exec -s prod 'cat > /tmp/file' << 'EOF'
content
EOF

# 多行脚本：整段当作远端命令（无命令参数时自动从 stdin 读取）
gssh exec -s prod << 'EOF'
cd /srv/app
make test
make deploy
EOF

printf 'cd /srv/app\nmake test\nmake deploy\n' | gssh exec -s prod --stdin
gssh exec -s prod --file ./deploy.sh

# 命令以 - 开头时用 -- 结束 flag
gssh exec -- --flag-like-binary --help
```

## 向远端 tmux 透传文本

`send` 复用远端已存在的 tmux pane/window；命令实际在那个 pane 原有的 shell 或 REPL 中执行，会保留其工作目录、环境变量和程序上下文。SSH 仅用于将文本粘贴到该 pane，默认自动发送 Enter。

```bash
gssh send -s prod --tmux deploy:0.1 "systemctl restart app"
gssh send -s prod --tmux deploy:0.1 --file ./commands.txt
printf 'tail -f /var/log/app.log\n' | gssh send -s prod --tmux deploy:0.1 --stdin
gssh send -s prod --tmux deploy:0.1 --no-enter "partial command"
```

远端需要有 tmux。`--tmux` 可省略，此时由 tmux 选择当前 target；`--no-enter` 可用于分段构造命令。

## 文件同步

```bash
# 单次同步（增量，MD5 比对）
gssh sync ./local_dir /remote/path/
gssh sync ./local_dir /remote/path/ --ignore .gsshignore   # 带忽略规则

# 注册后台同步（监听本地变动，自动触发）
gssh sync ./src /var/www/app --name myapp

# 查看同步状态
gssh sync --list

# 停止同步
gssh sync --stop myapp
```

Sync 工作机制：
- 首次同步：计算所有文件 MD5，上传全部，保存 manifest
- 后续同步：对比本地缓存（size+mtime 命中则不读文件），只上传 MD5 变化的文件
- manifest 文件：`.gssh-sync-manifest.json`，本地和远程各存一份

```bash
# 单文件上传/下载
gssh scp -put local.txt /remote/path/
gssh scp -get /remote/file.txt ./
```

`.gsshignore` 语法（gitignore 子集）：
```
# 注释
*.pyc
__pycache__/        # 仅匹配目录
.git/
config/secret.yaml  # 锚定路径
```
source 目录下存在 `.gsshignore` 时自动加载，也可用 `--ignore <file>` 指定。

## 端口转发

```bash
gssh forward -l 8080 -r 80        # 本地转发
gssh forward -R -l 9000 -r 3000   # 远程转发
gssh forward --list               # 列出
gssh forward --close <id>         # 关闭
```

## 会话管理

```bash
gssh list
gssh use --list
gssh use --forget prod
gssh disconnect                 # 保留记录，列表显示 disconnected，可 reconnect
gssh reconnect -s <id-or-alias>
gssh remove -s <id-or-alias>    # 显式从 daemon 移除会话
```

## 工作流

```yaml
# deploy.yaml
name: deploy
steps:
  - name: Build
    exec: "cd /app && go build"
    timeout: 60
  - name: Restart
    exec: "systemctl restart myapp"
```

```bash
gssh workflow run deploy -s prod
gssh workflow logs deploy
```

## 限制

- **su PAM 限制**：部分系统（Ubuntu 22.04+）要求 su 必须在 TTY 中运行，报 `su: must be run from a terminal` 时改用 sudo
- **不支持交互式命令**：vim、top、less 等需要 TTY 的命令不可用
- **超时**：`-t` 触发后远端进程被 SIGKILL，连接立即可用
- **stdin 大小**：单次 exec（含转发的 stdin）上限 32MB，更大的文件用 `scp` / `sync`
