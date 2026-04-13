# New Features

## 1. SSH Config Support

### Overview
`gssh` now supports reading SSH configuration from `~/.ssh/config`, allowing you to use host aliases instead of repeatedly specifying user, hostname, port, and identity file.

### Usage

#### Basic Configuration Example
Add this to your `~/.ssh/config`:

```
Host myserver
    HostName example.com
    User admin
    Port 2222
    IdentityFile ~/.ssh/id_rsa
```

#### Connect Using Host Alias
```bash
# Instead of:
gssh connect -u admin -h example.com -p 2222 -i ~/.ssh/id_rsa

# You can now simply use:
gssh connect myserver
```

#### Wildcard Support
SSH config wildcards are supported:
```
Host prod*
    HostName prod.example.com
    User produser
    Port 22
    IdentityFile ~/.ssh/prod_key

# Matches: prod-server-1, prod-app, etc.
gssh connect prod-server-1
```

### Supported SSH Config Keys
- `HostName` - The actual hostname/IP address
- `User` - SSH username
- `Port` - SSH port (default: 22)
- `IdentityFile` - Path to SSH private key (supports `~` expansion)

### Fallback Behavior
If a host alias is not found in SSH config, `gssh` will treat it as a direct hostname and require explicit `-u` flag or other parameters.

---

## 2. Quick File Upload and Execute (or Inline Commands)

### Overview
`gssh run` has three modes:
1. **Direct execution mode**: Upload a local executable file and run it directly
2. **Command execution mode** (`-c` flag): Execute a command string directly without file upload
3. **Upload + Execute mode** (`--exec` flag): Upload a file, then execute a separate command

Perfect for quick deployments, one-liners, and automation without manual steps.

### Usage

#### File Mode - Upload and Execute

```bash
# Upload and run a local file on remote (using current/default session)
gssh run deploy.sh

# Specify a session
gssh run -s <session_id> deploy.sh

# Pass arguments to the file
gssh run -s <session_id> deploy.sh production api-server

# Specify a different remote directory (instead of /tmp)
gssh run -d /home/user/scripts deploy.sh
```

#### Inline Mode - Execute Command Directly

```bash
# Run a Python one-liner
gssh run -c "python3 -c 'import json; print(json.dumps({\"status\": \"ok\"}))'"

# Run a Node.js command
gssh run -c "node -e 'console.log(Math.random())'"

# Run a shell command
gssh run -c "date && echo 'Current user:' && whoami"

# Run with pipes and redirection
gssh run -c "ps aux | grep python | wc -l"

# Specify a session for inline commands
gssh run -s <session_id> -c "uptime && free -h"
```

#### Upload + Execute Mode - Upload File(s), Then Execute Command

Upload one or more files to a specific location, then execute a separate command (great for packages, archives, or multi-step operations):

```bash
# Single file: upload tar.gz and extract + test
gssh run code.tar.gz -d /home/user/project --exec "tar xzf code.tar.gz && cd code && go test"

# Multiple files: upload multiple files then run a command
gssh run file1.tar.gz script.sh config.yml -d /home/user/build --exec "tar xzf file1.tar.gz && chmod +x script.sh && ./script.sh"

# Upload package and install
gssh run app-1.0.tar.gz install.sh -d /opt/app --exec "tar xzf app-1.0.tar.gz && ./install.sh"

# Upload with automatic cleanup after execution
gssh run source.zip setup.sh -d /tmp --exec "unzip source.zip && ./setup.sh && npm test" --cleanup

# Specify a session
gssh run -s <session_id> code.tar.gz go.mod go.sum -d /home/user/project --exec "tar xzf code.tar.gz && go test ./..."
```

This mode:
- Uploads all specified local files to the remote location (-d directory)
- Executes the command after all uploads complete
- The command can reference all uploaded files by their basename
- Optionally cleans up all uploaded files with `--cleanup`
- Returns the exit code from the executed command
- **New:** Supports multiple files - all uploaded to the same directory

#### How It Works
1. Uploads the local file to remote directory via SCP
2. Makes it executable (`chmod +x`)
3. Executes it with optional arguments
4. Displays output (stdout/stderr) in real-time
5. Automatically cleans up the temporary file

#### Options
- `-s session_id` - Session ID to use (optional, uses default if not specified)
- `-c command` - Execute inline command directly (no file upload, file mode disabled)
- `-d remote_dir` - Remote directory or full path where file will be uploaded (default: `/tmp`)
- `--exec command` - Command to execute after file upload (enables upload + execute mode)
- `--cleanup` - Delete uploaded file after execution (only with `--exec`)
- `-t timeout` - Timeout in seconds (optional, 0 = no timeout)

#### Example Workflow
```bash
# Create a persistent session
gssh connect myserver

# Run multiple files without reconnecting
gssh run -s <session_id> deploy.sh
gssh run -s <session_id> healthcheck.sh
gssh run -s <session_id> configure.sh production
```

#### Output Handling
All file output is displayed directly:
- Stdout prints to terminal
- Stderr prints to stderr  
- Exit code is preserved and used

### Supports Any Executable
The command works with:
- Shell scripts (`.sh`, `.bash`, etc.)
- Python scripts (`.py`)
- Go binaries
- Any executable file
- Text files with shebang (`#!/usr/bin/env node`, etc.)

---

## Examples

### Example 1: Shell Script Deployment
```bash
# deploy.sh
#!/bin/bash
set -e
cd /app
git pull origin main
npm install --production
npm run build
systemctl restart myapp
echo "✓ Deployment complete"
```

```bash
gssh connect prod-server
gssh run deploy.sh
```

### Example 2: Python Automation
```python
#!/usr/bin/env python3
# backup.py
import os
import subprocess

result = subprocess.run(['mysqldump', '-u', 'root', 'mydb'], 
                       capture_output=True)
with open('/backups/db.sql', 'wb') as f:
    f.write(result.stdout)
print("✓ Backup completed")
```

```bash
gssh run backup.py
```

### Example 3: Health Check
```bash
#!/bin/bash
# healthcheck.sh
echo "CPU: $(top -bn1 | grep 'Cpu(s)' | awk '{print $2}')"
echo "Memory: $(free -h | grep Mem | awk '{print $3 "/" $2}')"
echo "Disk: $(df -h / | tail -1 | awk '{print $5}')"
echo "Services:"
systemctl status app --no-pager
```

```bash
gssh run healthcheck.sh
```

### Example 4: Inline Commands (One-Liners)

Quick diagnostics and simple commands without file creation:

```bash
# Check memory usage
gssh run -c "free -h"

# Count running Python processes
gssh run -c "ps aux | grep python | grep -v grep | wc -l"

# Get current date and time
gssh run -c "date && uptime"

# Check disk space
gssh run -c "df -h /"

# List recent files
gssh run -c "ls -lhtr /var/log | tail -20"

# Python one-liner: calculate factorial
gssh run -c "python3 -c 'import math; print(math.factorial(10))'"

# Node.js one-liner: JSON processing
gssh run -c "node -e 'console.log(JSON.stringify({test: true}, null, 2))'"

# Monitor CPU in real-time (5 seconds)
gssh run -c "for i in {1..5}; do echo '=== Iteration' \$i '==='; top -bn1 | head -3; sleep 1; done"
```

### Example 5: Upload + Execute for Go Testing

Real-world example: upload code archive and run tests:

```bash
# Single file: upload tarball and run tests
tar czf code-snapshot.tar.gz .
gssh run code-snapshot.tar.gz -d /tmp/builds --exec "tar xzf code-snapshot.tar.gz && go test ./..."

# Multiple files: upload code + config files
gssh run code.tar.gz go.mod go.sum -d /home/builder --exec "tar xzf code.tar.gz && go test ./..."

# With cleanup and session
gssh run -s <session_id> code.tar.gz -d /home/builder --exec "tar xzf code.tar.gz && go test -v" --cleanup
```

**Old way (multiple commands):**
```bash
gssh scp -put code.tar.gz /tmp/builds/code.tar.gz
gssh exec "cd /tmp/builds && tar xzf code.tar.gz && go test ./..."
gssh exec "rm /tmp/builds/code.tar.gz"  # manual cleanup
```

**New way (single command):**
```bash
gssh run code.tar.gz -d /tmp/builds --exec "tar xzf code.tar.gz && go test ./..." --cleanup
```

### Example 5b: Multiple Files - Setup + Build + Test

```bash
# Upload multiple files needed for build
gssh run project.tar.gz Dockerfile build.sh -d /opt/ci --exec "tar xzf project.tar.gz && chmod +x build.sh && ./build.sh && go test ./..."

# Result: all 3 files uploaded to /opt/ci, then executed in order
```

### Example 6: Using SSH Config + Run Command

```bash
# ~/.ssh/config
Host staging-env
    HostName staging.example.com
    User deployer
    IdentityFile ~/.ssh/staging_key

Host prod-env
    HostName prod.example.com
    User deployer
    IdentityFile ~/.ssh/prod_key
```

```bash
# Quick deployment to staging
gssh connect staging-env
gssh run deploy.sh staging

# Or directly in one session flow
gssh connect prod-env
gssh run -d /opt/scripts deploy.sh production
gssh run healthcheck.sh

# Or use inline commands for quick checks
gssh run -c "systemctl status myapp"
gssh run -c "tail -50 /var/log/app.log"
```

### Example 7: Combined File + Inline Workflow

```bash
# Create session once
gssh connect prod-server

# Use file for complex scripts
gssh run -s <id> deploy.sh production

# Use inline for quick checks
gssh run -s <id> -c "systemctl status myapp"
gssh run -s <id> -c "curl -s http://localhost:8080/health | python3 -m json.tool"

# Complex one-liner with pipes
gssh run -s <id> -c "docker ps | grep myapp && echo '✓ Container running'"
```
