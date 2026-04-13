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
