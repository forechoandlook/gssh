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

## 2. Quick Script Upload and Execute

### Overview
`gssh run-script` combines SCP upload, permission setting, execution, and cleanup into a single command. Perfect for deployment workflows where you need to run a local script on a remote machine.

### Usage

#### Basic Usage
```bash
# Run a local script on the remote server (using current/default session)
gssh run-script deploy.sh

# Run with a specific session
gssh run-script -s <session_id> deploy.sh

# Run with arguments
gssh run-script -s <session_id> deploy.sh production api-server
```

#### How It Works
1. Reads the local script file
2. Writes it to remote `/tmp/` with a unique name
3. Makes it executable (`chmod +x`)
4. Executes it with optional arguments
5. Automatically cleans up the remote file

#### Options
- `-s session_id` - Session ID to use (optional)
- `-t timeout` - Timeout in seconds (optional)

#### Example Workflow
```bash
# First, create a session (reusable)
gssh connect myserver

# Deploy multiple times without reconnecting
gssh run-script -s <session_id> deploy.sh
gssh run-script -s <session_id> healthcheck.sh
gssh run-script -s <session_id> logs.sh "last 100 lines"
```

#### Script Output
All script output (stdout/stderr) is displayed directly:
- Stdout prints to terminal
- Stderr prints to stderr
- Exit code is preserved

### Perfect For
- One-time deployments
- Health checks
- Configuration validation
- Monitoring scripts
- Any automation that benefits from script files over inline commands

---

## Examples

### Example 1: Simple Deployment
```bash
# SSH Config (~/.ssh/config)
Host deploy-prod
    HostName prod.example.com
    User deployer
    IdentityFile ~/.ssh/deploy_key

# Usage
gssh connect deploy-prod
gssh run-script deploy.sh version-1.2.3
```

### Example 2: Multi-Step Automation
```bash
#!/bin/bash
# deploy.sh
set -e
echo "Starting deployment..."
cd /app
git pull
npm install
npm run build
systemctl restart app
echo "Deployment complete"
```

```bash
gssh connect prod-server
gssh run-script deploy.sh
```

### Example 3: Health Check Script
```bash
#!/bin/bash
# healthcheck.sh
echo "Checking CPU: $(top -bn1 | grep 'Cpu(s)' | awk '{print $2}')"
echo "Checking Memory: $(free -h | grep Mem | awk '{print $3 "/" $2}')"
echo "Checking Disk: $(df -h / | tail -1 | awk '{print $5}')"
echo "Checking Services:"
systemctl status app --no-pager
```

```bash
gssh run-script healthcheck.sh
```
