package protocol

import "encoding/json"

// Session represents an SSH session
type Session struct {
	ID       string `json:"id"`
	Host     string `json:"host"`
	User     string `json:"user"`
	Port     int    `json:"port"`
	Status   string `json:"status"`
	LastCmd  string `json:"last_cmd,omitempty"`
	Password string `json:"-"`
	KeyPath  string `json:"key_path,omitempty"`
	Alias    string `json:"alias,omitempty"`
}

// Forward represents a port forward
type Forward struct {
	ID     string `json:"id"`
	Type   string `json:"type"` // "local" or "remote"
	Local  int    `json:"local"`
	Remote int    `json:"remote"`
}

// ExecResult represents command execution result
type ExecResult struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

// Request represents a JSON-RPC request
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	ID      interface{}     `json:"id"`
}

// Response represents a JSON-RPC response
type Response struct {
	JSONRPC string      `json:"jsonrpc"`
	Result  interface{} `json:"result,omitempty"`
	Error   *Error      `json:"error,omitempty"`
	ID      interface{} `json:"id"`
}

// Error represents a JSON-RPC error
type Error struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

// JumpHostConfig describes a bastion/jump host for proxied SSH connections
type JumpHostConfig struct {
	User     string `json:"user"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Password string `json:"password,omitempty"`
	KeyPath  string `json:"key_path,omitempty"`
}

// Request params types
type ConnectParams struct {
	User     string          `json:"user"`
	Host     string          `json:"host"`
	Port     int             `json:"port"`
	Password string          `json:"password,omitempty"`
	KeyPath  string          `json:"key_path,omitempty"`
	JumpHost *JumpHostConfig `json:"jump_host,omitempty"`
	Alias    string          `json:"alias,omitempty"`
}

type DisconnectParams struct {
	SessionID string `json:"session_id"`
}

type ReconnectParams struct {
	SessionID string `json:"session_id"`
}

type ExecParams struct {
	SessionID    string `json:"session_id,omitempty"`
	Command      string `json:"command"`
	Timeout      int    `json:"timeout,omitempty"` // 超时时间（秒），0 表示无超时
	Sudo         bool   `json:"sudo,omitempty"`    // 是否以 sudo 运行
	SudoPassword string `json:"sudo_password,omitempty"`
	SudoUser     string `json:"sudo_user,omitempty"`  // -u 指定用户
	SudoLogin    bool   `json:"sudo_login,omitempty"` // -i login shell
	Su           bool   `json:"su,omitempty"`         // 是否以 su 运行
	SuPassword   string `json:"su_password,omitempty"`
	SuUser       string `json:"su_user,omitempty"`  // 切换到指定用户（默认 root）
	SuLogin      bool   `json:"su_login,omitempty"` // su - login shell
}

type ForwardParams struct {
	SessionID string `json:"session_id,omitempty"`
	Type      string `json:"type"` // "local" or "remote"
	Local     int    `json:"local"`
	Remote    int    `json:"remote"`
}

type ForwardCloseParams struct {
	ForwardID string `json:"forward_id"`
}

type UseParams struct {
	SessionID string `json:"session_id"`
}

// SCPParams represents SCP transfer parameters
type SCPParams struct {
	SessionID string `json:"session_id,omitempty"`
	Source    string `json:"source"`
	Dest      string `json:"dest"`
	IsUpload  bool   `json:"is_upload"` // true = upload (local->remote), false = download (remote->local)
}

// SCPResult represents SCP transfer result
type SCPResult struct {
	Success  bool   `json:"success"`
	Message  string `json:"message"`
	Bytes    int64  `json:"bytes"`
	Duration int64  `json:"duration_ms"`
}

// SFTPParams represents SFTP command parameters
type SFTPParams struct {
	SessionID string `json:"session_id,omitempty"`
	Command   string `json:"command"`
	Timeout   int    `json:"timeout,omitempty"` // 超时时间（秒），0 表示无超时 // "ls", "cd", "pwd", "mkdir", "rm", "rmdir"
	Path      string `json:"path"`
}
