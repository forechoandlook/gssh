package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gssh/internal/client"
	"gssh/internal/config"
	"gssh/internal/protocol"

	"golang.org/x/term"
)

var (
	socketPath = "127.0.0.1:7272"
	version    = "dev"
	commit     = "unknown"
)

func main() {
	// Parse global -socket and -env flags first
	args := os.Args[1:]
	var envFile string

	for i := 0; i < len(args); i++ {
		if (args[i] == "-socket" || args[i] == "-addr") && i+1 < len(args) {
			socketPath = args[i+1]
			args = append(args[:i], args[i+2:]...)
			i--
		} else if args[i] == "-env" && i+1 < len(args) {
			envFile = args[i+1]
			args = append(args[:i], args[i+2:]...)
			i--
		}
	}

	// Load environment variables from .env file
	if err := config.LoadEnv(envFile); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: %v\n", err)
		// Don't exit, just warn
	}

	// Check for version flag (wrapper prepends -socket, so check parsed args)
	if len(args) > 0 && (args[0] == "-v" || args[0] == "--version") {
		fmt.Printf("gssh version %s+%s\n", version, commit)
		os.Exit(0)
	}

	// Check for help flag
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		printUsage()
		os.Exit(0)
	}

	if len(args) < 1 {
		printUsage()
		os.Exit(1)
	}

	cmd := args[0]
	subArgs := args[1:]

	var err error
	switch cmd {
	case "connect":
		err = handleConnect(subArgs, socketPath)
	case "disconnect":
		err = handleDisconnect(subArgs, socketPath)
	case "remove", "rm":
		err = handleRemove(subArgs, socketPath)
	case "reconnect":
		err = handleReconnect(subArgs, socketPath)
	case "exec":
		err = handleExec(subArgs, socketPath)
	case "send":
		err = handleSend(subArgs, socketPath)
	case "list", "ls":
		err = handleList(socketPath)
	case "use":
		err = handleUse(subArgs, socketPath)
	case "forward":
		err = handleForward(subArgs, socketPath)
	case "scp":
		err = handleSCP(subArgs, socketPath)
	case "sync":
		err = handleSync(subArgs, socketPath)
	case "workflow":
		err = handleWorkflow(subArgs, socketPath)
	case "shutdown":
		err = handleShutdown(socketPath)
	case "restart":
		err = handleRestart(socketPath)
	case "update":
		err = handleUpdate()
	case "feedback":
		err = handleFeedback(subArgs, socketPath)
	case "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", cmd)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func isIPAddress(host string) bool {
	// Check for IPv4 pattern
	parts := strings.Split(host, ".")
	if len(parts) == 4 {
		for _, part := range parts {
			if part == "" {
				return false
			}
			for _, ch := range part {
				if ch < '0' || ch > '9' {
					return false
				}
			}
		}
		return true
	}
	// Check for IPv6 (simplistic: contains :)
	return strings.Contains(host, ":")
}

func resolveSSHConfig(host, user *string, port *int, keyPath *string) string {
	if isIPAddress(*host) || *user != "" || *port != 22 || *keyPath != "" {
		return ""
	}

	sshCfg, err := client.ParseSSHConfig(*host)
	if err != nil {
		return ""
	}

	alias := *host
	*user = sshCfg.User
	*host = sshCfg.Hostname
	*port = sshCfg.Port
	if sshCfg.IdentityFile != "" {
		*keyPath = sshCfg.IdentityFile
	}
	return alias
}

func readPassword() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		reader := bufio.NewReader(os.Stdin)
		fmt.Print("Password: ")
		password, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		return strings.TrimSuffix(password, "\n"), nil
	}

	fmt.Print("Password: ")
	bytePassword, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", err
	}
	return string(bytePassword), nil
}

func sendRequest(socketPath, method string, params interface{}) ([]byte, error) {
	conn, err := net.Dial("tcp", socketPath)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to daemon: %w", err)
	}
	defer conn.Close()

	var paramsJSON json.RawMessage
	if params != nil {
		paramsJSON, err = json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal params: %w", err)
		}
	}

	req := protocol.Request{
		JSONRPC: "2.0",
		Method:  method,
		Params:  paramsJSON,
		ID:      1,
	}

	reqData, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	reqData = append(reqData, '\n')

	_, err = conn.Write(reqData)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}

	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	line = line[:len(line)-1]

	var resp protocol.Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if resp.Error != nil {
		return nil, fmt.Errorf("RPC error: %s", resp.Error.Message)
	}

	result, err := json.Marshal(resp.Result)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal result: %w", err)
	}

	return result, nil
}

func parseJumpHost(jumpStr, jumpUser, jumpPassword, jumpKeyPath string) (*protocol.JumpHostConfig, error) {
	if jumpStr == "" {
		return nil, nil
	}

	jh := &protocol.JumpHostConfig{
		Port:     22,
		Password: jumpPassword,
		KeyPath:  jumpKeyPath,
	}

	// Split user@host:port
	rest := jumpStr
	if idx := strings.LastIndex(rest, ":"); idx != -1 {
		portStr := rest[idx+1:]
		p, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, fmt.Errorf("invalid jump host port %q", portStr)
		}
		jh.Port = p
		rest = rest[:idx]
	}
	if idx := strings.Index(rest, "@"); idx != -1 {
		jh.User = rest[:idx]
		jh.Host = rest[idx+1:]
	} else {
		jh.Host = rest
		jh.User = jumpUser
	}
	if jh.Host == "" {
		return nil, fmt.Errorf("jump host is required")
	}
	if jh.User == "" {
		return nil, fmt.Errorf("jump host user is required (use user@host or -JU flag)")
	}
	return jh, nil
}

type boolFlag interface {
	IsBoolFlag() bool
}

func parseInterspersed(fs *flag.FlagSet, args []string) {
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") {
			posArgs = append(posArgs, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if strings.Contains(name, "=") {
			flagArgs = append(flagArgs, arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
		fi := fs.Lookup(name)
		if fi == nil {
			continue
		}
		if bf, ok := fi.Value.(boolFlag); ok && bf.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	if err := fs.Parse(append(flagArgs, posArgs...)); err == flag.ErrHelp {
		// fs.Parse already printed the flag usage; exit cleanly instead of
		// falling through to the command logic with empty/partial args,
		// which previously produced a confusing spurious error.
		os.Exit(0)
	}
}

func resolveSavedSessionID(id string) (string, error) {
	if id == "" {
		return "", nil
	}
	sm, err := config.NewSessionManager()
	if err != nil {
		return "", fmt.Errorf("failed to load saved session aliases: %w", err)
	}
	return sm.GetSessionID(id), nil
}

func commandInput(fs *flag.FlagSet, fromStdin bool, filePath string) (string, error) {
	if fromStdin && filePath != "" {
		return "", fmt.Errorf("use only one of --stdin or --file")
	}
	if fromStdin {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("failed to read command from stdin: %w", err)
		}
		if len(data) == 0 {
			return "", fmt.Errorf("empty command from stdin")
		}
		return string(data), nil
	}
	if filePath != "" {
		data, err := os.ReadFile(filePath)
		if err != nil {
			return "", fmt.Errorf("failed to read command file: %w", err)
		}
		if len(data) == 0 {
			return "", fmt.Errorf("empty command file")
		}
		return string(data), nil
	}
	if fs.NArg() < 1 {
		return "", fmt.Errorf("command required")
	}
	return strings.Join(fs.Args(), " "), nil
}

func handleConnect(args []string, socketPath string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	user := fs.String("u", "", "Username")
	host := fs.String("h", "", "Host")
	port := fs.Int("p", 22, "Port")
	password := fs.String("P", "", "Password")
	keyPath := fs.String("i", "", "SSH key path")
	askPassword := fs.Bool("ask-pass", false, "Ask for password interactively")
	jumpStr := fs.String("J", "", "Jump/bastion host ([user@]host[:port])")
	jumpUser := fs.String("JU", "", "Jump host username (if not embedded in -J)")
	jumpPassword := fs.String("JP", "", "Jump host password")
	jumpKeyPath := fs.String("Ji", "", "Jump host SSH key path")

	parseInterspersed(fs, args)

	// Support positional argument as host alias or target host
	if fs.NArg() > 0 && *host == "" {
		*host = fs.Arg(0)
	}

	if *host == "" {
		return fmt.Errorf("host is required")
	}

	alias := resolveSSHConfig(host, user, port, keyPath)

	if *user == "" {
		return fmt.Errorf("user is required (specify with -u or in SSH config)")
	}

	if *password == "" && *askPassword {
		p, err := readPassword()
		if err != nil {
			return fmt.Errorf("failed to read password: %w", err)
		}
		*password = p
	}

	jumpHost, err := parseJumpHost(*jumpStr, *jumpUser, *jumpPassword, *jumpKeyPath)
	if err != nil {
		return fmt.Errorf("invalid jump host: %w", err)
	}

	params := protocol.ConnectParams{
		User:     *user,
		Host:     *host,
		Port:     *port,
		Password: *password,
		KeyPath:  *keyPath,
		JumpHost: jumpHost,
		Alias:    alias,
	}

	result, err := sendRequest(socketPath, "connect", params)
	if err != nil {
		return err
	}

	var session protocol.Session
	if err := json.Unmarshal(result, &session); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	if session.Alias != "" {
		fmt.Printf("Connected: %s@%s (%s) (ID: %s)\n", session.User, session.Alias, session.Host, session.ID)
	} else if jumpHost != nil {
		fmt.Printf("Connected: %s@%s via %s@%s (ID: %s)\n", session.User, session.Host, jumpHost.User, jumpHost.Host, session.ID)
	} else {
		fmt.Printf("Connected: %s@%s (ID: %s)\n", session.User, session.Host, session.ID)
	}
	return nil
}

func handleDisconnect(args []string, socketPath string) error {
	return handleSessionAction(args, socketPath, "disconnect", nil, "Disconnected")
}

func handleRemove(args []string, socketPath string) error {
	return handleSessionAction(args, socketPath, "remove", nil, "Session removed")
}

func handleReconnect(args []string, socketPath string) error {
	return handleSessionAction(args, socketPath, "reconnect", func(result []byte) error {
		var session protocol.Session
		if err := json.Unmarshal(result, &session); err != nil {
			return fmt.Errorf("failed to parse result: %w", err)
		}
		host := session.Host
		if session.Alias != "" {
			host = session.Alias + " (" + session.Host + ")"
		}
		fmt.Printf("Reconnected: %s@%s (ID: %s)\n", session.User, host, session.ID)
		return nil
	}, "")
}

func handleSessionAction(args []string, socketPath, method string, parseResult func([]byte) error, successMsg string) error {
	fs := flag.NewFlagSet(method, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	sessionID := fs.String("s", "", "Session ID")
	parseInterspersed(fs, args)

	sessionIDStr := *sessionID
	if sessionIDStr == "" && fs.NArg() > 0 {
		sessionIDStr = fs.Arg(0)
	}
	resolvedID, err := resolveSavedSessionID(sessionIDStr)
	if err != nil {
		return err
	}

	params := struct {
		SessionID string `json:"session_id"`
	}{SessionID: resolvedID}

	result, err := sendRequest(socketPath, method, params)
	if err != nil {
		return err
	}

	if parseResult != nil {
		return parseResult(result)
	}
	if successMsg != "" {
		fmt.Println(successMsg)
	}
	return nil
}

func handleExec(args []string, socketPath string) error {
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	sessionID := fs.String("s", "", "Session ID")
	timeout := fs.Int("t", 0, "Timeout in seconds (0 = no timeout)")
	useSudo := fs.Bool("sudo", false, "Run command with sudo")
	sudoPassword := fs.String("sudo-password", "", "sudo password")
	sudoUser := fs.String("sudo-user", "", "Run command as specified user (-u)")
	sudoLogin := fs.Bool("sudo-login", false, "Run sudo with login shell (-i)")
	askSudoPassword := fs.Bool("ask-sudo-pass", false, "Interactively ask for sudo password")
	useSu := fs.Bool("su", false, "Run command with su (for systems without sudo)")
	suPassword := fs.String("su-password", "", "su password")
	suUser := fs.String("su-user", "", "Switch to specified user (default: root)")
	suLogin := fs.Bool("su-login", false, "Run su with login shell (su -)")
	askSuPassword := fs.Bool("ask-su-pass", false, "Interactively ask for su password")
	waitSync := fs.String("wait-sync", "", "Wait for named sync watch to finish before executing")
	fromStdin := fs.Bool("stdin", false, "Read the command from standard input, preserving newlines")
	commandFile := fs.String("file", "", "Read the command from a file, preserving newlines")

	parseInterspersed(fs, args)

	command, err := commandInput(fs, *fromStdin, *commandFile)
	if err != nil {
		return err
	}
	resolvedID, err := resolveSavedSessionID(*sessionID)
	if err != nil {
		return err
	}

	// Check if sudo is needed
	needsSudo := *useSudo || strings.Contains(command, "sudo")
	if needsSudo && *sudoPassword == "" {
		if p := os.Getenv("GSSH_SUDO_PASSWORD"); p != "" {
			*sudoPassword = p
		}
	}
	if needsSudo && *askSudoPassword && *sudoPassword == "" {
		p, err := readPassword()
		if err != nil {
			return fmt.Errorf("failed to read sudo password: %w", err)
		}
		*sudoPassword = p
	}

	if *useSu && *suPassword == "" {
		if p := os.Getenv("GSSH_SU_PASSWORD"); p != "" {
			*suPassword = p
		}
	}
	if *useSu && *askSuPassword && *suPassword == "" {
		p, err := readPassword()
		if err != nil {
			return fmt.Errorf("failed to read su password: %w", err)
		}
		*suPassword = p
	}

	params := protocol.ExecParams{
		SessionID:    resolvedID,
		Command:      command,
		Timeout:      *timeout,
		Sudo:         needsSudo,
		SudoPassword: *sudoPassword,
		SudoUser:     *sudoUser,
		SudoLogin:    *sudoLogin,
		Su:           *useSu,
		SuPassword:   *suPassword,
		SuUser:       *suUser,
		SuLogin:      *suLogin,
		WaitSync:     *waitSync,
	}

	result, err := sendRequest(socketPath, "exec", params)
	if err != nil {
		return err
	}

	var execResult protocol.ExecResult
	if err := json.Unmarshal(result, &execResult); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	fmt.Print(execResult.Stdout)
	if execResult.Stderr != "" {
		fmt.Fprintf(os.Stderr, "%s", execResult.Stderr)
	}

	if execResult.ExitCode != 0 {
		os.Exit(execResult.ExitCode)
	}

	return nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\\"'\\\"'") + "'"
}

func tmuxPasteCommand(target, text string, pressEnter bool) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	decoded := fmt.Sprintf("(printf %%s %s | base64 -d 2>/dev/null || printf %%s %s | base64 -D)", shellQuote(encoded), shellQuote(encoded))
	targetArg := ""
	if target != "" {
		targetArg = " -t " + shellQuote(target)
	}
	command := decoded + " | tmux load-buffer - && tmux paste-buffer -d" + targetArg
	if pressEnter {
		command += " && tmux send-keys" + targetArg + " Enter"
	}
	return command
}

// handleSend pastes text into an existing remote tmux pane. Encoding the text
// locally keeps quotes, newlines, and shell metacharacters intact instead of
// treating them as part of the transport command.
func handleSend(args []string, socketPath string) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	sessionID := fs.String("s", "", "Session ID or saved alias")
	tmuxTarget := fs.String("tmux", "", "Remote tmux target pane/window (for example deploy:0.1)")
	fromStdin := fs.Bool("stdin", false, "Read text from standard input, preserving newlines")
	commandFile := fs.String("file", "", "Read text from a file, preserving newlines")
	noEnter := fs.Bool("no-enter", false, "Paste without sending Enter")

	parseInterspersed(fs, args)
	text, err := commandInput(fs, *fromStdin, *commandFile)
	if err != nil {
		return err
	}

	forwarded := tmuxPasteCommand(*tmuxTarget, text, !*noEnter)
	execArgs := []string{"--"}
	if *sessionID != "" {
		execArgs = append([]string{"-s", *sessionID, "--"}, forwarded)
	} else {
		execArgs = append(execArgs, forwarded)
	}
	return handleExec(execArgs, socketPath)
}

func handleList(socketPath string) error {
	result, err := sendRequest(socketPath, "list", nil)
	if err != nil {
		return err
	}

	var sessions []*protocol.Session
	if err := json.Unmarshal(result, &sessions); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	if len(sessions) == 0 {
		fmt.Println("No sessions")
		return nil
	}

	fmt.Println("ID,HOST/ALIAS,USER,STATUS")
	for _, s := range sessions {
		hostOrAlias := s.Host
		if s.Alias != "" {
			hostOrAlias = s.Alias + " (" + s.Host + ")"
		}
		fmt.Printf("%s,%s,%s,%s\n", s.ID, hostOrAlias, s.User, s.Status)
	}

	return nil
}

func handleUse(args []string, socketPath string) error {
	fs := flag.NewFlagSet("use", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	saveAlias := fs.String("save", "", "Save session with alias for future use")
	listAliases := fs.Bool("list", false, "List all saved session aliases")
	forgetAlias := fs.String("forget", "", "Remove a saved session alias")

	parseInterspersed(fs, args)

	sm, err := config.NewSessionManager()
	if err != nil {
		return fmt.Errorf("failed to initialize session manager: %w", err)
	}

	// Handle --list
	if *listAliases {
		aliases := sm.ListAliases()
		if len(aliases) == 0 {
			fmt.Println("No saved session aliases")
			return nil
		}

		fmt.Println("Alias,Session ID,Host,User")
		for _, sa := range aliases {
			fmt.Printf("%s,%s,%s,%s\n", sa.Alias, sa.SessionID, sa.Host, sa.User)
		}
		return nil
	}

	// Handle --forget
	if *forgetAlias != "" {
		if err := sm.DeleteAlias(*forgetAlias); err != nil {
			return err
		}
		fmt.Printf("Removed alias: %s\n", *forgetAlias)
		return nil
	}

	// Handle normal use or --save
	if fs.NArg() < 1 {
		return fmt.Errorf("session ID or alias required")
	}

	sessionIDOrAlias := fs.Arg(0)
	sessionID := sm.GetSessionID(sessionIDOrAlias)

	params := protocol.UseParams{
		SessionID: sessionID,
	}

	_, err = sendRequest(socketPath, "use", params)
	if err != nil {
		return err
	}

	// If --save is specified, save this alias
	if *saveAlias != "" {
		// Try to get session info from list
		listResult, err := sendRequest(socketPath, "list", nil)
		if err == nil {
			var sessions []*protocol.Session
			if json.Unmarshal(listResult, &sessions) == nil {
				for _, s := range sessions {
					if s.ID == sessionID {
						if err := sm.SaveAlias(*saveAlias, sessionID, s.Host, s.User); err != nil {
							return fmt.Errorf("failed to save alias: %w", err)
						}
						fmt.Printf("Using session: %s (ID: %s)\n", *saveAlias, sessionID)
						fmt.Printf("Saved as alias: %s\n", *saveAlias)
						return nil
					}
				}
			}
		}

		// If we couldn't get session info, still save but with limited info
		if err := sm.SaveAlias(*saveAlias, sessionID, "", ""); err != nil {
			return fmt.Errorf("failed to save alias: %w", err)
		}
		fmt.Printf("Using session: %s (ID: %s)\n", *saveAlias, sessionID)
		fmt.Printf("Saved as alias: %s\n", *saveAlias)
		return nil
	}

	fmt.Printf("Using session: %s\n", sessionID)
	return nil
}

func handleForward(args []string, socketPath string) error {
	fs := flag.NewFlagSet("forward", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	sessionID := fs.String("s", "", "Session ID")
	local := fs.Int("l", 0, "Local port")
	remote := fs.Int("r", 0, "Remote port")
	isRemote := fs.Bool("R", false, "Remote port forward")
	list := fs.Bool("list", false, "List all forwards")
	closeID := fs.String("close", "", "Close a forward by ID")

	parseInterspersed(fs, args)

	if *list {
		return handleForwardList(socketPath)
	}
	if *closeID != "" {
		params := protocol.ForwardCloseParams{ForwardID: *closeID}
		_, err := sendRequest(socketPath, "forward_close", params)
		if err != nil {
			return err
		}
		fmt.Printf("Forward %s closed\n", *closeID)
		return nil
	}

	if *local == 0 || *remote == 0 {
		return fmt.Errorf("local and remote ports are required")
	}

	forwardType := "local"
	if *isRemote {
		forwardType = "remote"
	}

	params := protocol.ForwardParams{
		SessionID: *sessionID,
		Type:      forwardType,
		Local:     *local,
		Remote:    *remote,
	}

	result, err := sendRequest(socketPath, "forward", params)
	if err != nil {
		return err
	}

	var forward protocol.Forward
	if err := json.Unmarshal(result, &forward); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	fmt.Printf("Forward started: %s %d:%d (ID: %s)\n", forward.Type, forward.Local, forward.Remote, forward.ID)
	return nil
}

func handleForwardList(socketPath string) error {
	result, err := sendRequest(socketPath, "forwards", nil)
	if err != nil {
		return err
	}

	var forwards []*protocol.Forward
	if err := json.Unmarshal(result, &forwards); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	if len(forwards) == 0 {
		fmt.Println("No forwards")
		return nil
	}

	fmt.Println("ID,LOCAL,REMOTE,TYPE")
	for _, f := range forwards {
		fmt.Printf("%s,%d,%d,%s\n", f.ID, f.Local, f.Remote, f.Type)
	}

	return nil
}

func handleSCP(args []string, socketPath string) error {
	fs := flag.NewFlagSet("scp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	sessionID := fs.String("s", "", "Session ID")
	isUpload := fs.Bool("put", false, "Upload mode (local->remote)")
	isDownload := fs.Bool("get", false, "Download mode (remote->local)")

	parseInterspersed(fs, args)

	if fs.NArg() < 2 {
		return fmt.Errorf("source and destination paths required")
	}

	source := fs.Arg(0)
	dest := fs.Arg(1)

	if !*isUpload && !*isDownload {
		return fmt.Errorf("must specify -put or -get")
	}

	// The daemon is a long-running background process with its own cwd,
	// unrelated to the caller's shell. Resolve the local-side path here
	// before it crosses the RPC boundary, or relative paths resolve
	// against the daemon's cwd instead of the caller's.
	if *isUpload {
		abs, err := filepath.Abs(source)
		if err != nil {
			return fmt.Errorf("failed to resolve local path %q: %w", source, err)
		}
		source = abs
	} else {
		abs, err := filepath.Abs(dest)
		if err != nil {
			return fmt.Errorf("failed to resolve local path %q: %w", dest, err)
		}
		dest = abs
	}

	resolvedID, err := resolveSavedSessionID(*sessionID)
	if err != nil {
		return err
	}

	params := protocol.SCPParams{
		SessionID: resolvedID,
		Source:    source,
		Dest:      dest,
		IsUpload:  *isUpload,
	}

	result, err := sendRequest(socketPath, "scp", params)
	if err != nil {
		return err
	}

	var scpResult protocol.SCPResult
	if err := json.Unmarshal(result, &scpResult); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	if scpResult.Success {
		fmt.Printf("Success: %s\n", scpResult.Message)
	} else {
		return fmt.Errorf("failed: %s", scpResult.Message)
	}

	return nil
}

func handleSync(args []string, socketPath string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	sessionID := fs.String("s", "", "Session ID")
	ignoreFile := fs.String("ignore", "", "Ignore file path (gitignore syntax); defaults to .gsshignore in source dir")
	name := fs.String("name", "", "Register as named sync watch (auto-sync on file changes)")
	list := fs.Bool("list", false, "List all registered sync watches")
	stop := fs.String("stop", "", "Stop a registered sync watch by name")

	parseInterspersed(fs, args)

	if *list {
		return handleSyncList(socketPath)
	}
	if *stop != "" {
		return handleSyncStop(*stop, socketPath)
	}

	if fs.NArg() < 2 {
		return fmt.Errorf("usage: gssh sync <local_dir> <remote_dir> [--name alias]")
	}

	localDir := fs.Arg(0)
	remoteDir := fs.Arg(1)

	// The daemon is a long-running background process with its own cwd,
	// unrelated to the caller's shell, so relative paths must be resolved
	// here before crossing the RPC boundary.
	absLocalDir, err := filepath.Abs(localDir)
	if err != nil {
		return fmt.Errorf("failed to resolve local path %q: %w", localDir, err)
	}
	localDir = absLocalDir

	resolvedID, err := resolveSavedSessionID(*sessionID)
	if err != nil {
		return err
	}

	var ignorePatterns []string
	ignoreFilePath := *ignoreFile
	if ignoreFilePath == "" {
		defaultIgnore := filepath.Join(localDir, ".gsshignore")
		if _, err := os.Stat(defaultIgnore); err == nil {
			ignoreFilePath = defaultIgnore
		}
	}
	if ignoreFilePath != "" {
		patterns, err := client.ParseIgnoreFile(ignoreFilePath)
		if err != nil {
			return fmt.Errorf("failed to read ignore file: %w", err)
		}
		ignorePatterns = patterns
	}

	if *name != "" {
		params := protocol.SyncWatchParams{
			SessionID:      resolvedID,
			Source:         localDir,
			Dest:           remoteDir,
			Name:           *name,
			IgnorePatterns: ignorePatterns,
		}
		result, err := sendRequest(socketPath, "sync_watch", params)
		if err != nil {
			return err
		}
		var watchResult protocol.SyncWatchResult
		if err := json.Unmarshal(result, &watchResult); err != nil {
			return fmt.Errorf("failed to parse result: %w", err)
		}
		if watchResult.Status == "stopped" {
			return fmt.Errorf("sync watch failed: %s", watchResult.Status)
		}
		fmt.Printf("Sync watch registered: %s -> %s (name: %s, status: %s)\n", localDir, remoteDir, watchResult.Name, watchResult.Status)
		return nil
	}

	params := protocol.SyncParams{
		SessionID:      resolvedID,
		Source:         localDir,
		Dest:           remoteDir,
		IgnorePatterns: ignorePatterns,
	}

	result, err := sendRequest(socketPath, "sync", params)
	if err != nil {
		return err
	}

	var syncResult protocol.SCPResult
	if err := json.Unmarshal(result, &syncResult); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	if syncResult.Success {
		fmt.Printf("Synced: %s\n", syncResult.Message)
	} else {
		return fmt.Errorf("sync failed: %s", syncResult.Message)
	}
	return nil
}

func handleSyncList(socketPath string) error {
	result, err := sendRequest(socketPath, "sync_list", nil)
	if err != nil {
		return err
	}

	var entries []*protocol.SyncListResult
	if err := json.Unmarshal(result, &entries); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	if len(entries) == 0 {
		fmt.Println("No sync watches")
		return nil
	}

	fmt.Println("ID\tLOCAL\tREMOTE\tSTATUS\tLAST_SYNC\tBYTES")
	for _, e := range entries {
		fmt.Printf("%s\t%s\t%s\t%s\t%s\t%d\n", e.Name, e.Source, e.Dest, e.Status, e.LastSync, e.LastBytes)
	}
	return nil
}

func handleSyncStop(name string, socketPath string) error {
	params := protocol.SyncStopParams{Name: name}
	_, err := sendRequest(socketPath, "sync_stop", params)
	if err != nil {
		return err
	}
	fmt.Printf("Stopped sync watch: %s\n", name)
	return nil
}

func handleLifecycle(socketPath, method string) error {
	sendRequest(socketPath, method, map[string]string{})
	fmt.Printf("Daemon %s\n", method+"ing")
	return nil
}

func handleShutdown(socketPath string) error {
	return handleLifecycle(socketPath, "shutdown")
}

func handleRestart(socketPath string) error {
	_, err := sendRequest(socketPath, "restart", map[string]string{})
	if err != nil {
		fmt.Println("Daemon restarting")
		return nil
	}
	fmt.Println("Daemon restarting")
	return nil
}

func handleUpdate() error {
	// Build local version string
	localVer := fmt.Sprintf("%s+%s", version, commit)

	// Download remote version file from GitHub
	resp, err := http.Get("https://github.com/forechoandlook/public_tools/releases/download/gssh-latest/version")
	if err != nil {
		return fmt.Errorf("failed to check remote version: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to fetch version file (HTTP %d)", resp.StatusCode)
	}

	versionData, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read version data: %w", err)
	}

	remoteVer := strings.TrimSpace(string(versionData))

	// Check if already up to date
	if localVer == remoteVer {
		fmt.Printf("gssh is already up to date (%s)\n", localVer)
		return nil
	}

	fmt.Printf("Updating gssh from %s to %s...\n", localVer, remoteVer)

	// Detect platform
	goos := runtime.GOOS
	goarch := runtime.GOARCH

	// Map architecture names
	arch := goarch
	if arch == "amd64" {
		arch = "amd64"
	} else if arch == "arm64" {
		arch = "arm64"
	} else {
		return fmt.Errorf("unsupported architecture: %s", goarch)
	}

	platform := fmt.Sprintf("%s-%s", goos, arch)

	// Download tar.gz from public_tools
	tarURL := fmt.Sprintf("https://github.com/forechoandlook/public_tools/releases/download/gssh-latest/gssh-%s.tar.gz", platform)

	resp, err = http.Get(tarURL)
	if err != nil {
		return fmt.Errorf("failed to download binary: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to download binary (HTTP %d). Platform %s may not be supported", resp.StatusCode, platform)
	}

	// Extract tar.gz to temporary location
	tmpDir := filepath.Join(os.TempDir(), fmt.Sprintf("gssh-update-%d", os.Getpid()))
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	gzr, err := gzip.NewReader(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to decompress: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("failed to read tar: %w", err)
		}

		targetPath := filepath.Join(tmpDir, header.Name)
		if header.Typeflag == tar.TypeDir {
			os.MkdirAll(targetPath, 0755)
		} else {
			if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
				return fmt.Errorf("failed to create directory: %w", err)
			}
			f, err := os.Create(targetPath)
			if err != nil {
				return fmt.Errorf("failed to create file: %w", err)
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return fmt.Errorf("failed to extract file: %w", err)
			}
			f.Close()
			os.Chmod(targetPath, 0755)
		}
	}

	// Get current executable path
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to get executable path: %w", err)
	}

	exeDir := filepath.Dir(exePath)
	exeName := filepath.Base(exePath)

	// Handle Windows .exe extension
	if runtime.GOOS == "windows" && !strings.HasSuffix(exeName, ".exe") {
		exeName = exeName + ".exe"
	}

	// Replace gssh binary
	newGsshPath := filepath.Join(tmpDir, fmt.Sprintf("gssh-%s", platform))
	if runtime.GOOS == "windows" {
		newGsshPath = newGsshPath + ".exe"
	}
	finalGsshPath := filepath.Join(exeDir, exeName)

	// Backup old binary
	backupPath := finalGsshPath + ".old"
	if err := os.Rename(finalGsshPath, backupPath); err != nil {
		return fmt.Errorf("failed to backup old binary: %w", err)
	}

	// Move new binary to final location
	if err := os.Rename(newGsshPath, finalGsshPath); err != nil {
		// Restore backup if move failed
		os.Rename(backupPath, finalGsshPath)
		return fmt.Errorf("failed to install new binary: %w", err)
	}

	// Also update gssh-daemon if present
	newDaemonPath := filepath.Join(tmpDir, fmt.Sprintf("gssh-daemon-%s", platform))
	if runtime.GOOS == "windows" {
		newDaemonPath = newDaemonPath + ".exe"
	}

	daemonName := "gssh-daemon"
	if runtime.GOOS == "windows" {
		daemonName = daemonName + ".exe"
	}
	finalDaemonPath := filepath.Join(exeDir, daemonName)

	if _, err := os.Stat(newDaemonPath); err == nil {
		daemonBackupPath := finalDaemonPath + ".old"
		if _, err := os.Stat(finalDaemonPath); err == nil {
			os.Rename(finalDaemonPath, daemonBackupPath)
		}
		if err := os.Rename(newDaemonPath, finalDaemonPath); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to update gssh-daemon: %v\n", err)
		}
	}

	// Clean up backup
	os.Remove(backupPath)
	os.Remove(finalDaemonPath + ".old")

	fmt.Printf("gssh updated to %s successfully!\n", remoteVer)
	return nil
}

func handleWorkflow(args []string, socketPath string) error {
	if len(args) < 1 {
		return fmt.Errorf("workflow command required: create|list|show|run|edit|delete")
	}

	subCmd := args[0]
	subArgs := args[1:]

	wm, err := config.NewWorkflowManager()
	if err != nil {
		return fmt.Errorf("failed to initialize workflow manager: %w", err)
	}

	switch subCmd {
	case "create":
		return handleWorkflowCreate(subArgs, wm)
	case "list":
		return handleWorkflowList(wm)
	case "show":
		return handleWorkflowShow(subArgs, wm)
	case "run":
		return handleWorkflowRun(subArgs, socketPath, wm)
	case "edit":
		return handleWorkflowEdit(subArgs, wm)
	case "delete":
		return handleWorkflowDelete(subArgs, wm)
	case "logs":
		return handleWorkflowLogs(subArgs)
	default:
		return fmt.Errorf("unknown workflow command: %s", subCmd)
	}
}

func handleWorkflowCreate(args []string, wm *config.WorkflowManager) error {
	if len(args) < 1 {
		return fmt.Errorf("workflow name required")
	}

	name := args[0]

	// Check if workflow already exists
	if _, err := wm.LoadWorkflow(name); err == nil {
		return fmt.Errorf("workflow %q already exists", name)
	}

	// For now, create an empty workflow with instructions
	workflow := &config.Workflow{
		Name: name,
		Steps: []config.WorkflowStep{
			{
				Name: "example",
				Exec: "echo 'Replace this with your command'",
			},
		},
	}

	if err := wm.SaveWorkflow(name, workflow); err != nil {
		return err
	}

	filePath := wm.GetWorkflowPath(name)
	fmt.Printf("Created workflow: %s\n", name)
	fmt.Printf("Edit %s to add your workflow steps\n", filePath)
	fmt.Printf("\nWorkflow format (YAML):\n")
	fmt.Printf(`name: %s
steps:
  - name: "Step 1 name"
    exec: "command to execute"
    env: ".env.prod"        # optional
    timeout: 30             # optional

  - name: "Step 2 name"
    exec: "another command"
`, name)

	return nil
}

func handleWorkflowList(wm *config.WorkflowManager) error {
	workflows, err := wm.ListWorkflows()
	if err != nil {
		return err
	}

	if len(workflows) == 0 {
		fmt.Println("No workflows found")
		return nil
	}

	fmt.Println("Available Workflows:")
	for _, wf := range workflows {
		fmt.Printf("  - %s\n", wf)
	}

	return nil
}

func handleWorkflowShow(args []string, wm *config.WorkflowManager) error {
	if len(args) < 1 {
		return fmt.Errorf("workflow name required")
	}

	name := args[0]
	workflow, err := wm.LoadWorkflow(name)
	if err != nil {
		return err
	}

	fmt.Printf("Workflow: %s\n", workflow.Name)
	fmt.Printf("Steps: %d\n", len(workflow.Steps))
	if workflow.Env != "" {
		fmt.Printf("Default Env: %s\n", workflow.Env)
	}
	fmt.Println("\nSteps:")

	for i, step := range workflow.Steps {
		fmt.Printf("  %d. %s\n", i+1, step.Name)
		fmt.Printf("     Command: %s\n", step.Exec)
		if step.Env != "" {
			fmt.Printf("     Env: %s\n", step.Env)
		}
		if step.Timeout > 0 {
			fmt.Printf("     Timeout: %d s\n", step.Timeout)
		}
	}

	return nil
}

func handleWorkflowRun(args []string, socketPath string, wm *config.WorkflowManager) error {
	fs := flag.NewFlagSet("workflow run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	sessionID := fs.String("s", "", "Session ID or alias")

	parseInterspersed(fs, args)

	if fs.NArg() < 1 {
		return fmt.Errorf("workflow name required")
	}

	workflowName := fs.Arg(0)
	workflow, err := wm.LoadWorkflow(workflowName)
	if err != nil {
		return err
	}

	// Resolve session ID using session manager
	sm, err := config.NewSessionManager()
	if err == nil {
		*sessionID = sm.GetSessionID(*sessionID)
	}

	// Create workflow log
	wfLog, err := config.NewWorkflowLog(workflowName, *sessionID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to create log: %v\n", err)
	}

	fmt.Printf("Running workflow: %s\n", workflowName)
	fmt.Printf("Log: %s\n", wfLog.GetLogPath())
	fmt.Println(strings.Repeat("-", 60))

	for i, step := range workflow.Steps {
		stepNum := i + 1
		fmt.Printf("\n[%d/%d] %s\n", stepNum, len(workflow.Steps), step.Name)

		stepLog := wfLog.AddStepLog(stepNum, step.Name, step.Exec)

		// Determine env file
		envFile := workflow.Env
		if step.Env != "" {
			envFile = step.Env
		}

		// Load env variables if specified
		if envFile != "" {
			if err := config.LoadEnv(envFile); err != nil {
				fmt.Fprintf(os.Stderr, "Warning: failed to load env %s: %v\n", envFile, err)
			}
		}

		// Build exec command with proper parameters
		execCmd := []string{step.Exec}
		if *sessionID != "" {
			execCmd = append([]string{"-s", *sessionID}, execCmd...)
		}
		if step.Timeout > 0 {
			execCmd = append([]string{"-t", fmt.Sprintf("%d", step.Timeout)}, execCmd...)
		}

		// Execute step using exec handler
		if err := handleExec(execCmd, socketPath); err != nil {
			// Parse error for better diagnostics
			wfLog.CompleteStep(stepLog, 1, "", err.Error())

			fmt.Fprintf(os.Stderr, "\n")
			fmt.Fprintf(os.Stderr, "❌ FAILED at step %d (%s)\n", stepNum, step.Name)
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			fmt.Fprintf(os.Stderr, "\nTo debug, check the log:\n")
			fmt.Fprintf(os.Stderr, "  cat %s\n", wfLog.GetLogPath())
			fmt.Fprintf(os.Stderr, "\nOr view all logs:\n")
			fmt.Fprintf(os.Stderr, "  gssh workflow logs %s\n", workflowName)

			wfLog.Finalize(false)
			return fmt.Errorf("workflow failed at step %d (%s)", stepNum, step.Name)
		}

		wfLog.CompleteStep(stepLog, 0, "", "")
	}

	wfLog.Finalize(true)

	fmt.Println("\n" + strings.Repeat("-", 60))
	fmt.Printf("✅ Workflow %q completed successfully\n", workflowName)
	fmt.Printf("Log saved: %s\n", wfLog.GetLogPath())

	return nil
}

func handleWorkflowEdit(args []string, wm *config.WorkflowManager) error {
	if len(args) < 1 {
		return fmt.Errorf("workflow name required")
	}

	name := args[0]

	// Check if workflow exists
	if _, err := wm.LoadWorkflow(name); err != nil {
		return err
	}

	filePath := wm.GetWorkflowPath(name)

	// Try to open with $EDITOR
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi" // Fallback to vi
	}

	cmd := exec.Command(editor, filePath)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to edit workflow: %w", err)
	}

	fmt.Printf("Workflow %q updated\n", name)
	return nil
}

func handleWorkflowLogs(args []string) error {
	lm, err := config.NewLogManager()
	if err != nil {
		return err
	}

	if len(args) < 1 {
		return fmt.Errorf("workflow name required")
	}

	workflowName := args[0]

	// If --tail or specific log file provided
	var tail bool
	var logFile string

	if len(args) > 1 {
		if args[1] == "--tail" || args[1] == "-f" {
			tail = true
		} else {
			logFile = args[1]
		}
	}

	// If no specific log file, get the latest one
	if logFile == "" {
		var err error
		logFile, err = lm.GetLatestLog(workflowName)
		if err != nil {
			// Try to show available logs
			logs, err2 := lm.GetLogsForWorkflow(workflowName)
			if err2 == nil && len(logs) > 0 {
				fmt.Printf("Available logs for %q:\n", workflowName)
				for _, l := range logs {
					fmt.Printf("  %s\n", l)
				}
				return fmt.Errorf("no latest log found, specify one from above")
			}
			return err
		}
	}

	// Read and display log
	content, err := lm.ReadLog(logFile)
	if err != nil {
		return err
	}

	fmt.Println(content)

	if tail {
		fmt.Println("\n(Press Ctrl+C to exit)")
		// Note: Real tail -f would require more complex implementation
		// For now just show the content once
	}

	return nil
}

func handleWorkflowDelete(args []string, wm *config.WorkflowManager) error {
	if len(args) < 1 {
		return fmt.Errorf("workflow name required")
	}

	name := args[0]

	// Confirm deletion
	fmt.Printf("Delete workflow %q? (y/N): ", name)
	var response string
	fmt.Scanln(&response)

	if strings.ToLower(response) != "y" {
		fmt.Println("Cancelled")
		return nil
	}

	if err := wm.DeleteWorkflow(name); err != nil {
		return err
	}

	fmt.Printf("Deleted workflow: %s\n", name)
	return nil
}

func printUsage() {
	fmt.Printf(`gssh - SSH Session Manager for Agents v%s

Usage:
  gssh connect [host_alias]
  gssh connect -u user -h host [-p port] [-i key_path] [-P password] [--ask-pass]
              [-J jump_user@jump_host[:port]] [-JP jump_password] [-Ji jump_key]
  gssh disconnect [session_id]                         # retain session for reconnect
  gssh remove [session_id]                             # permanently remove it from daemon
  gssh reconnect [session_id]
  gssh exec [-s session_id|saved_alias] [--stdin | --file command.sh] [--sudo] [--wait-sync name] "command"
  gssh send [-s session_id|saved_alias] [--tmux pane] [--stdin | --file commands.sh] [--no-enter] "command"
  gssh list
  gssh use <session_id> [--save <alias>]
  gssh use <alias>
  gssh use --list
  gssh use --forget <alias>
  gssh forward [-s session_id] -l local_port -r remote_port [-R]
  gssh forward --list                                  # list all forwards
  gssh forward --close <id>                            # close a forward
  gssh scp [-s session_id] -put <local> <remote>
  gssh scp [-s session_id] -get <remote> <local>
  gssh sync [-s session_id] <local_dir> <remote_dir> [--ignore .gsshignore]
  gssh sync <local_dir> <remote_dir> --name <alias>    # register auto-sync watch
  gssh sync --list                                     # list all sync watches
  gssh sync --stop <alias>                             # stop a sync watch
  gssh workflow create <name>
  gssh workflow list
  gssh workflow show <name>
  gssh workflow run <name> [-s session_id]
  gssh workflow edit <name>
  gssh workflow delete <name>
  gssh workflow logs <name> [log_file]
  gssh feedback [--type bug|feature|general] [--open] <description>
  gssh feedback [--type bug|feature|general] --open      # Open last feedback as GitHub issue
  gssh shutdown
  gssh restart
  gssh update
  gssh -v, --version

Options:
  -socket path         TCP address of daemon (default: 127.0.0.1:7272)
  -env file            Load environment variables from .env file
  -s session_id        Session ID
  -u user              Username
  -h host              Host
  -p port              Port (default: 22)
  -P password          Password
  -i key_path          SSH key path
  -J [user@]host[:port] Jump/bastion host
  -JU user             Jump host username (if not in -J)
  -JP password         Jump host password
  -Ji key_path         Jump host SSH key path
  --sudo               Enable sudo mode
  --ask-pass           Ask for password interactively
  --ask-sudo-pass      Ask for sudo password interactively
  --sudo-password      sudo password
  --sudo-user          Run command as specified user (-u)
  --sudo-login         Run sudo with login shell (-i)
  --su                 Enable su mode (for systems without sudo)
  --ask-su-pass        Ask for su password interactively
  --su-password        su password
  --su-user            Switch to specified user (default: root)
  --su-login           Run su with login shell (su -)
  --save <alias>       Save session as alias (for use command)
  --list               List saved session aliases (for use command)
  --forget <alias>     Remove saved alias (for use command)
  --stdin              Read command/text from standard input without changing newlines
  --file path          Read command/text from a file without changing newlines
  --tmux target        Paste text into a remote tmux pane/window (send command)
  --no-enter           Do not send Enter after a tmux paste (send command)
  -l local             Local port
  -r remote            Remote port
  -R                   Remote port forward (default: local)
  -put                 Upload (local -> remote)
  -get                 Download (remote -> local)
  -d remote_dir        Remote directory for uploaded file (default: /tmp)
  -t timeout           Timeout in seconds (for exec command)
  -v, --version        Show version
  --type               Feedback type: bug, feature, or general (default: general)
  --open               Open GitHub issue in browser with pre-filled content

Examples:
  gssh connect -u admin -h 192.168.1.1 -P password
  gssh connect -u admin -h 192.168.1.1 -P pass -J jump@bastion.example.com -JP jumppass
  gssh use <session_id> --save prod    # Save session as "prod" alias
  gssh use prod                         # Use saved alias
  gssh use --list                       # Show all saved aliases
  gssh exec "ls -la"
  printf 'cd /srv/app\nmake deploy\n' | gssh exec -s prod --stdin
  gssh send -s prod --tmux deploy:0.1 --file deploy-commands.sh
  gssh exec --sudo --sudo-password 1234 "ls /root/"
  gssh forward -l 8080 -r 80
  gssh scp -put local.txt /home/user/remote.txt
  gssh sync ./local_dir /home/user/remote_dir
  gssh sync ./local_dir /home/user/remote_dir --ignore .gsshignore
  gssh workflow create deploy
  gssh workflow list
  gssh workflow show deploy
  gssh workflow run deploy -s prod
  gssh workflow edit deploy
  gssh workflow delete deploy
  gssh workflow logs deploy              # View latest log
  gssh workflow logs deploy deploy_2024-01-01_12-00-00.log  # View specific log
  gssh feedback "exec sudo 命令有时挂起"   # Record feedback locally
  gssh feedback --type bug "daemon crash" --open  # Record and open GitHub issue
  gssh feedback --open                   # Open last feedback as GitHub issue
  gssh shutdown
  gssh restart

SSH Config Support:
  For 'gssh connect', you can use host aliases from ~/.ssh/config:
  gssh connect my_host_alias
  This will automatically read User, Hostname, Port, and IdentityFile from config.
`, version)
}

type FeedbackEntry struct {
	ID          string `json:"id"`
	Timestamp   string `json:"timestamp"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Version     string `json:"version"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	SessionInfo string `json:"session_info,omitempty"`
}

func generateFeedbackID() string {
	// Format: fb_YYYYMMDD_random6chars
	t := time.Now()
	dateStr := t.Format("20060102")

	// Simple random hex string (6 chars)
	randNum := rand.Intn(0xFFFFFF)
	randStr := fmt.Sprintf("%06x", randNum)

	return fmt.Sprintf("fb_%s_%s", dateStr, randStr)
}

func buildFeedbackEntry(description string, feedbackType string, sessionID string, socketPath string) FeedbackEntry {
	entry := FeedbackEntry{
		ID:          generateFeedbackID(),
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		Type:        feedbackType,
		Description: description,
		Version:     fmt.Sprintf("%s+%s", version, commit),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
	}

	// Try to get session info from daemon
	if _, err := net.Dial("tcp", socketPath); err == nil {
		result, err := sendRequest(socketPath, "list", map[string]interface{}{})
		if err == nil {
			var sessions []protocol.Session
			if err := json.Unmarshal(result, &sessions); err == nil {
				entry.SessionInfo = fmt.Sprintf("%d active sessions", len(sessions))
			}
		}
	}

	return entry
}

func appendFeedback(entry FeedbackEntry) error {
	dir, err := config.GetGsshConfigDir()
	if err != nil {
		return err
	}

	path := filepath.Join(dir, "feedback.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()

	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(f, "%s\n", line)
	return err
}

func openGitHubIssue(entry FeedbackEntry) error {
	// Build the issue title (truncate description to 60 chars)
	desc := entry.Description
	if len(desc) > 60 {
		desc = desc[:60] + "..."
	}
	title := fmt.Sprintf("[gssh] %s: %s", entry.Type, desc)

	// Build the issue body
	body := fmt.Sprintf(`**Version**: %s
**OS**: %s/%s
**Type**: %s

**Description**:
%s

---
Recorded: %s (ID: %s)`, entry.Version, entry.OS, entry.Arch, entry.Type, entry.Description, entry.Timestamp, entry.ID)

	if entry.SessionInfo != "" {
		body = body + fmt.Sprintf("\n**Context**: %s", entry.SessionInfo)
	}

	// URL encode and construct GitHub URL
	base := "https://github.com/forechoandlook/public_tools/issues/new"
	params := url.Values{}
	params.Set("title", title)
	params.Set("body", body)
	params.Set("labels", "gssh")

	githubURL := base + "?" + params.Encode()

	// Open in browser
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("open", githubURL)
	} else {
		cmd = exec.Command("xdg-open", githubURL)
	}

	return cmd.Run()
}

func handleFeedback(args []string, socketPath string) error {
	fs := flag.NewFlagSet("feedback", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	feedbackType := fs.String("type", "general", "Feedback type: bug|feature|general")
	openIssue := fs.Bool("open", false, "Open GitHub issue in browser")
	parseInterspersed(fs, args)

	description := strings.Join(fs.Args(), " ")

	// If only --open flag, open without saving
	if *openIssue && description == "" {
		// Try to read last feedback entry
		dir, err := config.GetGsshConfigDir()
		if err != nil {
			return fmt.Errorf("failed to get config dir: %v", err)
		}

		path := filepath.Join(dir, "feedback.jsonl")
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("no feedback found. Please provide a description: gssh feedback <description>")
		}

		// Get last line
		lines := strings.Split(string(content), "\n")
		var lastEntry FeedbackEntry
		for i := len(lines) - 1; i >= 0; i-- {
			if lines[i] == "" {
				continue
			}
			if err := json.Unmarshal([]byte(lines[i]), &lastEntry); err == nil {
				return openGitHubIssue(lastEntry)
			}
		}
		return fmt.Errorf("failed to parse feedback entries")
	}

	// Require description unless --open was used
	if description == "" {
		return fmt.Errorf("usage: gssh feedback [--type bug|feature|general] [--open] <description>")
	}

	// Build and save entry
	entry := buildFeedbackEntry(description, *feedbackType, "", socketPath)
	if err := appendFeedback(entry); err != nil {
		return err
	}

	fmt.Printf("Feedback saved (ID: %s)\n", entry.ID)

	// Open issue if requested
	if *openIssue {
		fmt.Println("Opening GitHub issue...")
		return openGitHubIssue(entry)
	}

	fmt.Println("Use 'gssh feedback --open' to file a GitHub issue.")
	return nil
}

func init() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-c
		term.Restore(int(os.Stdin.Fd()), &term.State{})
		os.Exit(1)
	}()
}
