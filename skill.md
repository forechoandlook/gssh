# gssh 使用指南

## 快速开始

### 1. 安装

```bash
git clone <repository-url>
cd gssh
go build -o bin/daemon cmd/daemon/main.go
go build -o bin/gssh cmd/gssh/main.go
./homebrew/install.sh
```

### 2. 基本使用

```bash
# 连接 SSH（交互式输入密码，更安全）
gssh connect -u admin1 -h 192.168.1.100 --ask-pass

# 执行命令
gssh exec "ls -la"

# 列出 session
gssh list
```

## 核心概念

- **daemon**: 后台服务，管理 SSH 连接
- **session**: 一个 SSH 连接会话
- **默认 session**: 不指定 session ID 时使用的会话

## 命令列表

| 命令 | 说明 |
|------|------|
| `connect` | 建立新 SSH 连接 |
| `exec` | 执行命令 |
| `list` | 列出所有 session |
| `use` | 切换默认 session |
| `disconnect` | 断开 session |
| `reconnect` | 重连 session |
| `forward` | 端口转发 |
| `forwards` | 列出转发 |
| `forward-close` | 关闭转发 |
| `scp` | 文件传输（上/下载） |
| `sftp` | SFTP 操作（ls/mkdir/rm） |

## 认证方式

### 1. 交互式密码输入（推荐）

```bash
# SSH 密码 - 交互式输入，不回显
gssh connect -u admin -h 192.168.1.100 --ask-pass

# 端口默认 22
gssh connect -u admin -h 192.168.1.100 -p 22 --ask-pass
```

### 2. 命令行密码（不推荐）

```bash
gssh connect -u admin -h 192.168.1.100 -P mypassword
```

### 3. SSH 密钥认证（推荐）

```bash
# 使用密钥连接
gssh connect -u admin -h 192.168.1.100 -i ~/.ssh/id_rsa
```

## sudo 命令

当需要 root 权限时，使用 `-S` 或 `--ask-sudo-pass`：

```bash
# 交互式输入 sudo 密码（推荐）
gssh exec --ask-sudo-pass "sudo apt update"

# 命令行提供 sudo 密码
gssh exec -S your_sudo_password "sudo systemctl restart nginx"
```

## 端口转发

```bash
# 本地转发：localhost:8080 -> remote:80
gssh forward -l 8080 -r 80

# 远程转发：remote:9000 -> localhost:3000
gssh forward -R -l 9000 -r 3000
```

## 文件传输（SFTP/SCP）

### 上传文件（本地 -> 远程）

```bash
gssh scp -put /path/to/local/file.txt /path/to/remote/file.txt
```

### 下载文件（远程 -> 本地）

```bash
gssh scp -get /path/to/remote/file.txt /path/to/local/file.txt
```

### SFTP 操作

```bash
# 列出远程目录
gssh sftp -c ls -p /home/user

# 创建远程目录
gssh sftp -c mkdir -p /home/user/newdir

# 删除远程文件
gssh sftp -c rm -p /home/user/file.txt
```

## 典型工作流

```bash
# 1. 连接远程主机（交互式输入密码）
gssh connect -u admin -h 192.168.1.100 --ask-pass

# 2. 执行命令（使用默认 session）
gssh exec "pwd"
gssh exec "uname -a"

# 3. 执行需要 sudo 的命令
gssh exec --ask-sudo-pass "sudo apt update"

# 4. 上传文件
gssh scp -put ./config.yaml /tmp/config.yaml

# 5. 断开连接
gssh disconnect
```

## Session 管理

```bash
# 列出所有 session
gssh list

# 切换默认 session
gssh use <session_id>

# 重连指定 session
gssh reconnect -s <session_id>

# 断开指定 session
gssh disconnect -s <session_id>
```

## 服务管理

```bash
# 启动
brew services start gssh

# 停止
brew services stop gssh

# 状态
brew services list
```

## 命令行选项汇总

| 选项 | 说明 |
|------|------|
| `-socket path` | Unix socket 路径 |
| `-s session_id` | 指定 session |
| `-u user` | 用户名 |
| `-h host` | 主机地址 |
| `-p port` | SSH 端口（默认 22） |
| `-P password` | SSH 密码 |
| `-i key_path` | SSH 密钥路径 |
| `-l local` | 本地端口 |
| `-r remote` | 远程端口 |
| `-R` | 远程端口转发 |
| `-put` | 上传模式 |
| `-get` | 下载模式 |
| `-c command` | SFTP 命令 |
| `-S password` | sudo 密码 |
| `--ask-pass` | 交互式输入 SSH 密码 |
| `--ask-sudo-pass` | 交互式输入 sudo 密码 |

## 注意事项

- Agent 使用场景：无状态，每次请求独立完成
- 优先使用 `--ask-pass` 交互式输入密码，更安全
- Session 状态由 daemon 维护，CLI 只负责发送请求
- SFTP 传输使用 SSH 协议，不需要远程机器安装额外工具
