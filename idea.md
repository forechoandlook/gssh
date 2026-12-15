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
| **SSH Client** | 封装 SSH 连接逻辑，支持 Key/密码/键盘交互认证 |
| **Port Forwarder** | 处理 TCP 流量转发 |

## 3. 功能需求

### 3.1 连接管理

- [x] 建立 SSH 连接，创建新 session
- [x] 断开指定 session
- [x] 手动重连指定 session
- [x] 列出所有 session（显示 ID、主机、状态）
- [x] 切换默认 session

### 3.2 命令执行

- [x] 在指定 session 执行命令
- [x] 在默认 session 执行命令
- [x] 返回 stdout + stderr
- [x] 返回命令退出码

### 3.3 端口转发

- [x] 本地端口转发（-l: local -> remote）
- [ ] 远程端口转发（-R: remote -> local）
- [x] 列出所有转发
- [x] 关闭指定转发

### 3.4 重连机制

- [x] 检测连接断开
- [x] 立即自动重连
- [ ] 重连成功后恢复端口转发

### 3.5 认证支持

- [x] SSH Key 认证
- [x] 密码认证
- [x] 键盘交互认证

### 3.6 被连接机器要求

- 标准 SSH 服务
- 可用 SSH 账号
- **零配置**，无需安装任何 agent

## 4. 命令行接口

### 4.1 连接管理命令

```bash
# 建立新 session
gssh connect -u user -h host [-p port] [-i key_path] [-P password]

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
gssh exec -s <session_id> "ls"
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
    ID      string    // session ID (UUID)
    Host    string    // 主机地址
    User    string    // 用户名
    Port    int       // 端口
    Status  string    // connected, disconnected, reconnecting
    KeyPath string    // SSH 密钥路径
}
```

## 7. 输出格式

### 7.1 list 命令输出示例

```
ID                                      HOST              USER    STATUS
8d89a0a0-ab03-4a1a-a818-101c6b2f6155  139.196.175.163  admin1  connected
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

## 8. 使用示例

### 8.1 密码认证连接

```bash
# 启动 daemon
gssh daemon &

# 连接 SSH
gssh connect -u admin1 -h 139.196.175.163 -p 7080 -P 1234

# 执行命令
gssh exec "ls -la"
```

### 8.2 密钥认证连接

```bash
gssh connect -u admin1 -h 139.196.175.163 -p 7080 -i ~/.ssh/id_rsa
```

### 8.3 Session 管理

```bash
# 列出所有 session
gssh list

# 切换默认 session
gssh use <session_id>

# 断开 session
gssh disconnect -s <session_id>

# 重连 session
gssh reconnect -s <session_id>
```

## 9. 项目结构

```
gssh/
├── cmd/
│   ├── daemon/main.go       # daemon 主程序
│   └── gssh/main.go        # CLI 主程序
├── internal/
│   ├── client/
│   │   ├── ssh.go          # SSH 客户端封装
│   │   └── ssh_test.go     # SSH 客户端测试
│   ├── portforward/
│   │   └── forwarder.go    # 端口转发实现
│   ├── protocol/
│   │   ├── types.go        # 协议类型定义
│   │   └── types_test.go   # 协议类型测试
│   └── session/
│       ├── manager.go       # Session 管理器
│       └── manager_test.go  # Session 管理器测试
├── pkg/
│   └── rpc/
│       └── handler.go       # RPC 处理器
├── go.mod
└── .gitignore
```

## 10. 测试结果

### 单元测试

```
=== RUN   TestExpandPath                          PASS
=== RUN   TestNewAuthMethodsFromKeyPath           PASS
=== RUN   TestSessionJSON                         PASS
=== RUN   TestExecResultJSON                      PASS
=== RUN   TestForwardJSON                         PASS
=== RUN   TestNewManager                          PASS
=== RUN   TestManagerList                         PASS
=== RUN   TestManagerUse                          PASS
=== RUN   TestManagerGetDefaultID                 PASS
=== RUN   TestManagerListForwards                 PASS
```

### 功能测试（密码认证）

| 测试项 | 结果 |
|--------|------|
| 连接 SSH | ✅ 通过 |
| 列出 session | ✅ 通过 |
| 执行命令（默认 session） | ✅ 通过 |
| 执行命令（指定 session ID） | ✅ 通过 |
| 断开 session | ✅ 通过 |
| 重连 session | ✅ 通过 |
| 重连后执行命令 | ✅ 通过 |
