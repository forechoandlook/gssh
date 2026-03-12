# gssh 需求文档

## 1. 项目概述

gssh 是一个供 Agent 使用的 SSH Session 管理工具。通过 Go 语言实现，支持：

- 多个 SSH Session 并发管理
- 命令执行与结果透传
- TCP 流量转发
- 断联自动重连
- 被连接机器零配置（普通 SSH 即可）

## 2. 整体架构

### 2.1 Client-Server 模式

```
┌─────────────────┐      IPC       ┌─────────────────┐
│   gssh CLI      │ ───────────▶  │   gssh daemon   │
│   (Agent)       │   JSON/RPC    │   (后台进程)     │
└─────────────────┘                └────────┬────────┘
                                           │
                                    ┌──────▼──────┐
                                    │  Session    │
                                    │  Manager    │
                                    └──────┬──────┘
                                           │
                              ┌────────────┼────────────┐
                              ▼            ▼            ▼
                        ┌──────────┐ ┌──────────┐ ┌──────────┐
                        │ Session 1│ │ Session 2│ │ Session n│
                        │ (SSH)    │ │ (SSH)    │ │ (SSH)    │
                        └──────────┘ └──────────┘ └──────────┘
```

### 2.2 组件职责

| 组件 | 职责 |
|------|------|
| **gssh daemon** | 后台进程，管理所有 SSH session，处理重连 |
| **gssh CLI** | Agent 的接口工具，通过 Unix socket 与 daemon 通信 |
| **Session Manager** | 管理多个 SSH 连接，维护状态，处理断联重连 |
| **SSH Client** | 封装 SSH 连接逻辑，支持 Key/密码/Agent Forward |
| **Port Forwarder** | 处理 TCP 流量转发 |

## 3. 功能需求

### 3.1 连接管理

- [ ] 建立 SSH 连接，创建新 session
- [ ] 断开指定 session
- [ ] 手动重连指定 session
- [ ] 列出所有 session（显示 ID、主机、状态）
- [ ] 切换默认 session

### 3.2 命令执行

- [ ] 在指定 session 执行命令
- [ ] 在默认 session 执行命令
- [ ] 返回 stdout + stderr
- [ ] 返回命令退出码

### 3.3 端口转发

- [ ] 本地端口转发（-l: local -> remote）
- [ ] 远程端口转发（-R: remote -> local）
- [ ] 列出所有转发
- [ ] 关闭指定转发

### 3.4 重连机制

- [ ] 检测连接断开
- [ ] 立即自动重连
- [ ] 重连成功后恢复端口转发

### 3.5 认证支持

- [ ] SSH Key 认证
- [ ] 密码认证
- [ ] SSH Agent Forward

### 3.6 被连接机器要求

- 标准 SSH 服务
- 可用 SSH 账号
- **零配置**，无需安装任何 agent

## 4. 命令行接口

### 4.1 连接管理命令

```bash
# 建立新 session
gssh connect user@host [-p port] [-i key_path]

# 断开指定 session
gssh disconnect [-s session_id]

# 重连指定 session
gssh reconnect [-s session_id]

# 列出所有 session
gssh list

# 切换默认 session
gssh use <session_id>
```

### 4.2 命令执行命令

```bash
# 在默认 session 执行命令
gssh exec "ls -la"

# 在指定 session 执行命令
gssh exec -s 1 "ls"
```

### 4.3 端口转发命令

```bash
# 本地端口转发：本地 8080 -> 远程 80
gssh forward -l 8080 -r 80

# 远程端口转发：远程 9000 -> 本地 9000
gssh forward -R 9000 -r 9000

# 列出所有转发
gssh forwards

# 关闭指定转发
gssh forward-close <id>
```

## 5. 通信协议

- **daemon <-> CLI**: 通过 Unix socket (`/tmp/gssh.sock`) 通信
- **协议格式**: JSON-RPC 2.0
- **认证**: 使用 Unix socket 权限控制

## 6. Session 状态

```go
type Session struct {
    ID       string    // session ID
    Host     string    // 主机地址
    User     string    // 用户名
    Status   string    // connected, disconnected, reconnecting
    SSHConn  interface{} // 底层 SSH 连接
    LastCmd  string    // 最近执行的命令
}
```

## 7. 输出格式

### 7.1 list 命令输出示例

```
ID    HOST              USER    STATUS
1     192.168.1.100    root    connected
2     192.168.1.101    admin   reconnecting
```

### 7.2 exec 命令输出格式

```json
{
    "stdout": "...",
    "stderr": "...",
    "exit_code": 0
}
```

### 7.3 forwards 命令输出示例

```
ID    LOCAL    REMOTE    TYPE
1     8080     80        local
2     9000     9000       remote
```
