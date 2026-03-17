# gssh - SSH Session Manager for Agents

gssh 是一个供 Agent 使用的 SSH Session 管理工具。通过 Go 语言实现，支持多个 SSH 会话管理、命令执行、端口转发和自动重连。

## 特性

- 多个 SSH Session 并发管理
- 命令执行与结果透传（stdout/stderr/exit code）
- TCP 端口转发（本地/远程）
- 断线自动重连
- 支持密码认证和 SSH 密钥认证
- 被连接机器零配置（普通 SSH 即可）
- SFTP 文件传输支持（上传/下载）

## 安装

### 方式一：Homebrew（推荐）

```bash
# 添加 tap（未来会支持）
# brew tap forechoandlook/gssh
# brew install gssh

# 暂时使用手动安装方式
git clone https://github.com/forechoandlook/gssh.git
cd gssh
go build -o bin/daemon cmd/daemon/main.go
go build -o bin/gssh cmd/gssh/main.go
./homebrew/install.sh
```

### 方式二：直接安装

```bash
# 克隆项目
git clone https://github.com/forechoandlook/gssh.git
cd gssh

# 构建
go build -o bin/daemon cmd/daemon/main.go
go build -o bin/gssh cmd/gssh/main.go

# 复制到系统路径
cp bin/daemon /usr/local/bin/gssh-daemon
cp bin/gssh /usr/local/bin/gssh
```

## 服务管理（macOS）

### 使用 launchctl

```bash
# 启动服务
launchctl start com.gssh.daemon

# 停止服务
launchctl stop com.gssh.daemon

# 查看状态
launchctl list | grep gssh

# 卸载服务
launchctl unload ~/Library/LaunchAgents/gssh.plist
rm ~/Library/LaunchAgents/gssh.plist
```

### 使用 Homebrew services

```bash
# 启动（首次安装后自动启动）
brew services start gssh

# 停止
brew services stop gssh

# 查看状态
brew services list

# 重启
brew services restart gssh
```

### 使用 PM2（跨平台）

```bash
# 安装 PM2
npm install -g pm2

# 启动 daemon
pm2 start gssh-daemon.sh --name gssh

# 保存并设置开机自启
pm2 save
pm2 startup
```

## 使用方法

### 连接 SSH（密码认证）

```bash
gssh connect -u admin1 -h 139.196.175.163 -p 7080 -P 1234
```

### 连接 SSH（密钥认证）

```bash
gssh connect -u admin1 -h example.com -i ~/.ssh/id_rsa
```

### 执行命令

```bash
# 使用默认 session
gssh exec "ls -la"

# 指定 session
gssh exec -s <session_id> "pwd"
```

### 端口转发

```bash
# 本地端口转发：本地 8080 -> 远程 80
gssh forward -l 8080 -r 80
```

### 文件传输与同步（SFTP/SCP/SYNC）

```bash
# 上传文件或文件夹（本地 -> 远程）
gssh scp -put /path/to/local/file.txt /path/to/remote/file.txt
gssh sync -put /path/to/local/dir /path/to/remote/dir

# 下载文件或文件夹（远程 -> 本地）
gssh scp -get /path/to/remote/file.txt /path/to/local/file.txt
gssh sync -get /path/to/remote/dir /path/to/local/dir

# 列出远程目录
gssh sftp -c ls -p /path/to/remote/dir

# 创建远程目录
gssh sftp -c mkdir -p /path/to/remote/newdir

# 删除远程文件
gssh sftp -c rm -p /path/to/remote/file.txt
```

### Session 管理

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

## 命令行选项

| 选项 | 说明 |
|------|------|
| `-socket path` | Unix socket 路径（默认：/tmp/gssh.sock） |
| `-s session_id` | Session ID |
| `-u user` | 用户名 |
| `-h host` | 主机地址 |
| `-p port` | 端口（默认：22） |
| `-P password` | 密码 |
| `-i key_path` | SSH 密钥路径 |
| `-l local` | 本地端口 |
| `-r remote` | 远程端口 |
| `-R` | 远程端口转发 |
| `-put` | 上传模式（本地 -> 远程） |
| `-get` | 下载模式（远程 -> 本地） |
| `-c command` | SFTP 命令（ls/mkdir/rm） |
| `-p path` | SFTP 路径 |

## 开发

### 运行测试

```bash
go test ./...
```

### 代码结构

- `cmd/daemon/` - daemon 主程序
- `cmd/gssh/` - CLI 主程序
- `internal/client/` - SSH 客户端封装
- `internal/session/` - Session 管理器
- `internal/portforward/` - 端口转发
- `internal/protocol/` - 协议类型定义
- `pkg/rpc/` - RPC 处理器
- `homebrew/` - Homebrew 安装文件
