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

## 2. Quick File Upload and Execute

### Overview
`gssh run` combines SCP upload, permission setting, execution, and automatic cleanup into a single command. Perfect for quick deployments, running local files remotely without manual steps.

### Usage

#### Basic Usage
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

#### How It Works
1. Uploads the local file to remote directory via SCP
2. Makes it executable (`chmod +x`)
3. Executes it with optional arguments
4. Displays output (stdout/stderr) in real-time
5. Automatically cleans up the temporary file

#### Options
- `-s session_id` - Session ID to use (optional, uses default if not specified)
- `-d remote_dir` - Remote directory for temporary file (default: `/tmp`)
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

### Example 4: Using SSH Config + Run Command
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
```
