---
name: use-gssh
description: "Manage SSH sessions with gssh CLI for agents"
allowed-tools: Read, Write, Glob, Grep, Bash
triggers:
  - gssh
---
## 安装

```bash
npm install -g @zzzwy/gssh

# 检查更新
gssh update
```

## 启动

```bash
# 放后台启动
gssh-daemon &

# 推荐使用pm2 管理
pm2 start gssh-daemon --name gssh   
```

## 连接认证

```bash
# 使用密码
gssh connect -u user -h host -p password

# SSH 密钥
gssh connect -u user -h host -i ~/.ssh/id_rsa
```

## 核心命令

| 命令            | 说明             |
| --------------- | ---------------- |
| `connect`       | 建立 SSH 连接    |
| `exec`          | 执行命令         |
| `scp` / `sync`  | 文件传输与同步   |
| `sftp`          | SFTP 操作        |
| `forward`       | 端口转发         |
| `forwards`      | 列出所有端口转发 |
| `forward-close` | 关闭端口转发     |
| `list`          | 列出 session     |
| `use`           | 切换默认 session |

## 执行命令

```bash
# 普通命令
gssh exec "ls -la"

# 带超时命令
gssh exec -t 10 "ls -la"

# sudo 命令
gssh exec --sudo --sudo-password "password" "sudo systemctl restart nginx"

# sudo 以其他用户运行
gssh exec --sudo --sudo-password "password" --sudo-user "www-data" "whoami"

# sudo login shell
gssh exec --sudo --sudo-password "password" --sudo-login "whoami"

# 后台运行（推荐格式）
gssh exec "nohup python3 app.py > /dev/null 2>&1 &"
gssh exec "python3 app.py &"

推荐使用 `nohup command > /dev/null 2>&1 &` 格式，可确保命令立即返回且不阻塞。
```

## 文件传输

```bash
# 上传本地文件/文件夹 -> 远程
gssh scp -put local.txt /remote/path/
gssh sync -put local_dir /remote/path/

# 下载远程文件/文件夹 -> 本地
gssh scp -get /remote/file.txt ./
gssh sync -get /remote/dir ./

# SFTP 目录操作
gssh sftp -c ls -p /home/user
gssh sftp -c mkdir -p /home/user/newdir
gssh sftp -c rm -p /home/user/file.txt
```

## 端口转发

```bash
# 本地转发: localhost:8080 -> remote:80
gssh forward -l 8080 -r 80

# 远程转发: remote:9000 -> localhost:3000
gssh forward -R -l 9000 -r 3000

# 列出所有端口转发
gssh forwards

# 关闭端口转发
gssh forward-close <forward_id>
```

## Session 管理

```bash
gssh list                    # 列出所有 session
gssh use <session-id>        # 切换默认 session
gssh disconnect             # 断开
gssh reconnect -s <id>     # 重连
```

## 选项汇总

| 选项              | 说明               |
| ----------------- | ------------------ |
| `-s`              | session ID         |
| `-u`              | 用户名             |
| `-h`              | 主机地址           |
| `-p`              | 端口（默认 22）    |
| `-P`              | SSH 密码           |
| `-i`              | SSH 密钥           |
| `-l`              | 本地端口           |
| `-r`              | 远程端口           |
| `-R`              | 远程端口转发       |
| `-put/-get`       | 上传/下载          |
| `--sudo`          | 启用 sudo 模式 |
| `--sudo-password`  | sudo 密码 |
| `--sudo-user`      | 以指定用户运行 sudo |
| `--sudo-login`    | sudo login shell（-i） |
| `--ask-pass`      | 交互输入 SSH 密码  |
| `--ask-sudo-pass` | 交互输入 sudo 密码 |

## 问题解决

如果forward或者exec卡住，可以重启daemon解决
