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
# 连接 SSH
gssh connect -u admin1 -h 192.168.1.100 -P 1234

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

## 典型工作流

```bash
# 1. 连接远程主机
gssh connect -u admin -h 192.168.1.100 -P password

# 2. 执行命令（使用默认 session）
gssh exec "pwd"
gssh exec "uname -a"

# 3. 断开连接
gssh disconnect

# 4. 重连
gssh reconnect -s <session-id>
```

## SSH 密钥认证

```bash
# 使用密钥连接
gssh connect -u admin -h 192.168.1.100 -i ~/.ssh/id_rsa
```

## 端口转发

```bash
# 本地转发：localhost:8080 -> remote:80
gssh forward -l 8080 -r 80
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

## 注意事项

- Agent 使用场景：无状态，每次请求独立完成
- sudo 命令：需要配置 passwordless sudo 或使用密钥认证
- Session 状态由 daemon 维护，CLI 只负责发送请求
