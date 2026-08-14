package protocol

import "encoding/json"

type Session struct {
	ID      string `json:"id"`
	Host    string `json:"host"`
	User    string `json:"user"`
	Port    int    `json:"port"`
	Status  string `json:"status"`
	LastCmd string `json:"last_cmd,omitempty"`
	KeyPath string `json:"key_path,omitempty"`
	Alias   string `json:"alias,omitempty"`
}

type Forward struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Local   int    `json:"local"`
	Remote  int    `json:"remote"`
	Failed  bool   `json:"failed"`
	LastErr string `json:"last_error,omitempty"`
}

type ExecResult struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	ID      interface{}     `json:"id"`
}

type Response struct {
	JSONRPC string      `json:"jsonrpc"`
	Result  interface{} `json:"result,omitempty"`
	Error   *Error      `json:"error,omitempty"`
	ID      interface{} `json:"id"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type JumpHostConfig struct {
	User     string `json:"user"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Password string `json:"password,omitempty"`
	KeyPath  string `json:"key_path,omitempty"`
}

type ConnectParams struct {
	User     string          `json:"user"`
	Host     string          `json:"host"`
	Port     int             `json:"port"`
	Password string          `json:"password,omitempty"`
	KeyPath  string          `json:"key_path,omitempty"`
	JumpHost *JumpHostConfig `json:"jump_host,omitempty"`
	Alias    string          `json:"alias,omitempty"`
}

type SessionIDParams struct {
	SessionID string `json:"session_id"`
}

type ReconnectParams struct {
	SessionID string `json:"session_id"`
}

// MaxRPCMessageSize is the largest JSON-RPC request the daemon will accept.
// It has to fit an exec command plus optional stdin (the ssh
// `cmd << 'EOF'` pattern), including JSON/base64 overhead.
const MaxRPCMessageSize = 32 << 20

type ExecParams struct {
	SessionID    string `json:"session_id,omitempty"`
	Command      string `json:"command"`
	Timeout      int    `json:"timeout,omitempty"`
	Sudo         bool   `json:"sudo,omitempty"`
	SudoPassword string `json:"sudo_password,omitempty"`
	SudoUser     string `json:"sudo_user,omitempty"`
	SudoLogin    bool   `json:"sudo_login,omitempty"`
	Su           bool   `json:"su,omitempty"`
	SuPassword   string `json:"su_password,omitempty"`
	SuUser       string `json:"su_user,omitempty"`
	SuLogin      bool   `json:"su_login,omitempty"`
	WaitSync     string `json:"wait_sync,omitempty"`
	// Stdin is forwarded to the remote command, matching OpenSSH.
	// encoding/json marshals []byte as base64.
	Stdin []byte `json:"stdin,omitempty"`
}

type ForwardParams struct {
	SessionID string `json:"session_id,omitempty"`
	Type      string `json:"type"`
	Local     int    `json:"local"`
	Remote    int    `json:"remote"`
}

type ForwardCloseParams struct {
	ForwardID string `json:"forward_id"`
}

type UseParams struct {
	SessionID string `json:"session_id"`
}

type SCPParams struct {
	SessionID string `json:"session_id,omitempty"`
	Source    string `json:"source"`
	Dest      string `json:"dest"`
	IsUpload  bool   `json:"is_upload"`
}

type SCPResult struct {
	Success  bool   `json:"success"`
	Message  string `json:"message"`
	Bytes    int64  `json:"bytes"`
	Duration int64  `json:"duration_ms"`
}

type SyncParams struct {
	SessionID      string   `json:"session_id,omitempty"`
	Source         string   `json:"source"`
	Dest           string   `json:"dest"`
	IgnorePatterns []string `json:"ignore_patterns,omitempty"`
}

type SyncWatchParams struct {
	SessionID      string   `json:"session_id,omitempty"`
	Source         string   `json:"source"`
	Dest           string   `json:"dest"`
	Name           string   `json:"name,omitempty"`
	IgnorePatterns []string `json:"ignore_patterns,omitempty"`
}

type SyncStopParams struct {
	Name string `json:"name"`
}

type SyncWatchResult struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Dest   string `json:"dest"`
	Status string `json:"status"`
}

type SyncListResult struct {
	Name      string `json:"name"`
	Source    string `json:"source"`
	Dest      string `json:"dest"`
	Status    string `json:"status"`
	LastSync  string `json:"last_sync,omitempty"`
	LastBytes int64  `json:"last_bytes"`
}
