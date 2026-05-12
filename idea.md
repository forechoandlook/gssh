# gssh 需求文档

## 1. 项目概述

gssh 是一个供 Agent 使用的 SSH Session 管理工具。通过 Go 语言实现，支持：

- 多个 SSH Session 并发管理
- 命令执行与结果透传
- TCP 流量转发
- 基于 MD5 的增量文件同步（后台 watch + 手动 sync）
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
| **gssh daemon** | 后台进程，管理所有 SSH session，处理重连，运行 Sync Watch |
| **gssh CLI** | Agent 的接口工具，通过 TCP socket 与 daemon 通信 |
| **Session Manager** | 管理多个 SSH 连接，维护状态，处理断联重连，管理 Sync Watch |
| **Sync Watch** | fsnotify 监听本地目录，变动后触发 MD5 增量同步 |
| **SSH Client** | 封装 SSH 连接逻辑，支持 Key/密码/键盘交互认证 |
| **Port Forwarder** | 处理 TCP 流量转发 |

## 3. Sync 同步机制

### 3.1 单次同步

```
gssh sync ./src /var/www/app
```

流程：
1. 读取本地 manifest（`.gssh-sync-local-manifest.json`），包含每个文件的 `{size, mtime, md5}`
2. 读取远程 manifest（`.gssh-sync-manifest.json`），包含同样结构
3. 遍历本地目录：
   - size+mtime 命中本地缓存 → 复用 MD5（不读文件）
   - size+mtime 变化 → 重新计算 MD5
   - 与远程 manifest 比对 MD5，相同则跳过，不同则上传
4. 写回两份 manifest

### 3.2 后台同步（Sync Watch）

```
gssh sync ./src /var/www/app --name myapp
gssh exec --wait-sync myapp "bash deploy.sh"
```

流程：
1. 注册 Sync Watch，fsnotify 监听本地目录
2. 文件变动后 500ms 防抖，触发一次 Sync
3. daemon 后台运行 sync，状态变化：watching → syncing → idle
4. `--wait-sync` 等待 sync 完成后执行命令
