package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"gssh/internal/protocol"

	"golang.org/x/term"
)

const (
	defaultSocketPath = "/tmp/gssh.sock"
	version          = "0.1.0"
)

var (
	socketPath = flag.String("socket", defaultSocketPath, "Unix socket path")
)

func main() {
	// Check for version flag before parsing
	if len(os.Args) > 1 && (os.Args[1] == "-v" || os.Args[1] == "--version") {
		fmt.Printf("gssh version %s\n", version)
		os.Exit(0)
	}

	// Check for help flag before parsing
	for _, arg := range os.Args[1:] {
		if arg == "-h" || arg == "--help" {
			printUsage()
			os.Exit(0)
		}
	}

	flag.Parse()

	if flag.NArg() < 1 {
		printUsage()
		os.Exit(1)
	}

	cmd := flag.Arg(0)

	var err error
	switch cmd {
	case "connect":
		err = handleConnect()
	case "disconnect":
		err = handleDisconnect()
	case "reconnect":
		err = handleReconnect()
	case "exec":
		err = handleExec()
	case "list", "ls":
		err = handleList()
	case "use":
		err = handleUse()
	case "forward":
		err = handleForward()
	case "forwards":
		err = handleForwards()
	case "forward-close":
		err = handleForwardClose()
	case "scp":
		err = handleSCP()
	case "sftp":
		err = handleSFTP()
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

// readPassword reads password from terminal without echo
func readPassword() (string, error) {
	// Check if stdin is a terminal
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		// Try to read from stdin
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

// readPassphrase reads passphrase from terminal without echo
func readPassphrase() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		reader := bufio.NewReader(os.Stdin)
		fmt.Print("Key passphrase: ")
		passphrase, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		return strings.TrimSuffix(passphrase, "\n"), nil
	}

	fmt.Print("Key passphrase: ")
	bytePassphrase, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", err
	}
	return string(bytePassphrase), nil
}

func sendRequest(method string, params interface{}) ([]byte, error) {
	conn, err := net.Dial("unix", *socketPath)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to daemon: %w", err)
	}
	defer conn.Close()

	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal params: %w", err)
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

	// Add newline to signal end of request
	reqData = append(reqData, '\n')

	_, err = conn.Write(reqData)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}

	// Read line by line
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	// Remove trailing newline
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

func handleConnect() error {
	user := flag.String("u", "", "Username")
	host := flag.String("h", "", "Host")
	port := flag.Int("p", 22, "Port")
	password := flag.String("P", "", "Password")
	keyPath := flag.String("i", "", "SSH key path")
	askPassword := flag.Bool("ask-pass", false, "Ask for password interactively")
	askPassphrase := flag.Bool("ask-passphrase", false, "Ask for key passphrase interactively")

	flag.CommandLine.Parse(flag.Args()[1:])

	if *user == "" || *host == "" {
		return fmt.Errorf("user and host are required")
	}

	// If no password provided via flag and -ask-pass is set, read interactively
	if *password == "" && *askPassword {
		p, err := readPassword()
		if err != nil {
			return fmt.Errorf("failed to read password: %w", err)
		}
		*password = p
	}

	// If key path provided and -ask-passphrase is set, read interactively
	if *keyPath != "" && *askPassphrase {
		passphrase, err := readPassphrase()
		if err != nil {
			return fmt.Errorf("failed to read passphrase: %w", err)
		}
		// Note: Passphrase support would require modifying the SSH client
		// For now, we'll just warn that it's not supported
		if passphrase != "" {
			fmt.Println("Note: Passphrase for keys is not yet supported, ignoring")
		}
	}

	params := protocol.ConnectParams{
		User:     *user,
		Host:     *host,
		Port:     *port,
		Password: *password,
		KeyPath:  *keyPath,
	}

	result, err := sendRequest("connect", params)
	if err != nil {
		return err
	}

	var session protocol.Session
	if err := json.Unmarshal(result, &session); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	fmt.Printf("Connected: %s@%s (ID: %s)\n", session.User, session.Host, session.ID)
	return nil
}

func handleDisconnect() error {
	sessionID := flag.String("s", "", "Session ID")
	flag.CommandLine.Parse(flag.Args()[1:])

	params := protocol.DisconnectParams{
		SessionID: *sessionID,
	}

	_, err := sendRequest("disconnect", params)
	if err != nil {
		return err
	}

	fmt.Println("Disconnected")
	return nil
}

func handleReconnect() error {
	sessionID := flag.String("s", "", "Session ID")
	flag.CommandLine.Parse(flag.Args()[1:])

	params := protocol.ReconnectParams{
		SessionID: *sessionID,
	}

	result, err := sendRequest("reconnect", params)
	if err != nil {
		return err
	}

	var session protocol.Session
	if err := json.Unmarshal(result, &session); err != nil {
		return fmt.Errorf("failed to parse result: %w", err)
	}

	fmt.Printf("Reconnected: %s@%s (ID: %s)\n", session.User, session.Host, session.ID)
	return nil
}

func handleExec() error {
	// Get remaining args after "exec"
	args := flag.Args()[1:]

	sessionID := flag.String("s", "", "Session ID")
	sudoPassword := flag.String("S", "", "sudo password (will prompt if empty and -s flag used)")
	askSudoPassword := flag.Bool("ask-sudo-pass", false, "Interactively ask for sudo password")

	flag.CommandLine.Parse(args)

	if flag.NArg() < 1 {
		return fmt.Errorf("command required")
	}
	command := strings.Join(flag.Args(), " ")

	// If sudo password needed but not provided, prompt for it
	if *askSudoPassword && *sudoPassword == "" {
		p, err := readPassword()
		if err != nil {
			return fmt.Errorf("failed to read sudo password: %w", err)
		}
		*sudoPassword = p
	}

	// If command contains sudo and password provided, wrap the command
	if *sudoPassword != "" && strings.Contains(command, "sudo") {
		// Use printf to pipe password to sudo -S
		command = fmt.Sprintf("printf '%%s\\n' '%s' | %s -S", *sudoPassword, command)
	}

	params := protocol.ExecParams{
		SessionID: *sessionID,
		Command:   command,
	}

	result, err := sendRequest("exec", params)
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

func handleList() error {
	result, err := sendRequest("list", nil)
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

	fmt.Println("ID                                      HOST              USER    STATUS")
	for _, s := range sessions {
		fmt.Printf("%-38s %-17s %-7s %s\n", s.ID, s.Host, s.User, s.Status)
	}

	return nil
}

func handleUse() error {
	flag.CommandLine.Parse(flag.Args()[1:])

	if flag.NArg() < 1 {
		return fmt.Errorf("session ID required")
	}
	sessionIDStr := flag.Arg(0)

	params := protocol.UseParams{
		SessionID: sessionIDStr,
	}

	_, err := sendRequest("use", params)
	if err != nil {
		return err
	}

	fmt.Printf("Using session: %s\n", sessionIDStr)
	return nil
}

func handleForward() error {
	sessionID := flag.String("s", "", "Session ID")
	local := flag.Int("l", 0, "Local port")
	remote := flag.Int("r", 0, "Remote port")
	isRemote := flag.Bool("R", false, "Remote port forward")

	flag.CommandLine.Parse(flag.Args()[1:])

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

	result, err := sendRequest("forward", params)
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

func handleForwards() error {
	result, err := sendRequest("forwards", nil)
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

	fmt.Println("ID    LOCAL    REMOTE    TYPE")
	for _, f := range forwards {
		fmt.Printf("%-5s %-7d %-8d %s\n", f.ID[:8], f.Local, f.Remote, f.Type)
	}

	return nil
}

func handleForwardClose() error {
	flag.CommandLine.Parse(flag.Args()[1:])

	if flag.NArg() < 1 {
		return fmt.Errorf("forward ID required")
	}
	forwardID := flag.Arg(0)

	params := protocol.ForwardCloseParams{
		ForwardID: forwardID,
	}

	_, err := sendRequest("forward_close", params)
	if err != nil {
		return err
	}

	fmt.Printf("Forward %s closed\n", forwardID)
	return nil
}

func handleSCP() error {
	sessionID := flag.String("s", "", "Session ID")
	isUpload := flag.Bool("put", false, "Upload mode (local->remote)")
	isDownload := flag.Bool("get", false, "Download mode (remote->local)")

	flag.CommandLine.Parse(flag.Args()[1:])

	if flag.NArg() < 2 {
		return fmt.Errorf("source and destination paths required")
	}

	source := flag.Arg(0)
	dest := flag.Arg(1)

	if !*isUpload && !*isDownload {
		return fmt.Errorf("must specify -put or -get")
	}

	params := protocol.SCPParams{
		SessionID: *sessionID,
		Source:    source,
		Dest:      dest,
		IsUpload:  *isUpload,
	}

	result, err := sendRequest("scp", params)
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

func handleSFTP() error {
	sessionID := flag.String("s", "", "Session ID")
	command := flag.String("c", "", "SFTP command (ls, mkdir, rm)")
	path := flag.String("p", ".", "Path")

	flag.CommandLine.Parse(flag.Args()[1:])

	if *command == "" {
		return fmt.Errorf("SFTP command required (-c ls|mkdir|rm)")
	}

	switch *command {
	case "ls":
		params := protocol.SFTPParams{
			SessionID: *sessionID,
			Command:   "ls",
			Path:      *path,
		}
		result, err := sendRequest("sftp_list", params)
		if err != nil {
			return err
		}

		var files []string
		if err := json.Unmarshal(result, &files); err != nil {
			return fmt.Errorf("failed to parse result: %w", err)
		}

		for _, f := range files {
			fmt.Println(f)
		}

	case "mkdir":
		params := protocol.SFTPParams{
			SessionID: *sessionID,
			Command:   "mkdir",
			Path:      *path,
		}
		_, err := sendRequest("sftp_mkdir", params)
		if err != nil {
			return err
		}
		fmt.Printf("Directory created: %s\n", *path)

	case "rm":
		params := protocol.SFTPParams{
			SessionID: *sessionID,
			Command:   "rm",
			Path:      *path,
		}
		_, err := sendRequest("sftp_remove", params)
		if err != nil {
			return err
		}
		fmt.Printf("File removed: %s\n", *path)

	default:
		return fmt.Errorf("unknown SFTP command: %s", *command)
	}

	return nil
}

func printUsage() {
	fmt.Printf(`gssh - SSH Session Manager for Agents v%s

Usage:
  gssh connect -u user -h host [-p port] [-i key_path] [-P password] [--ask-pass]
  gssh disconnect [-s session_id]
  gssh reconnect [-s session_id]
  gssh exec [-s session_id] [-S password | --ask-sudo-pass] "command"
  gssh list
  gssh use <session_id>
  gssh forward [-s session_id] -l local_port -r remote_port [-R]
  gssh forwards
  gssh forward-close <forward_id>
  gssh scp [-s session_id] -put <local> <remote>
  gssh scp [-s session_id] -get <remote> <local>
  gssh sftp [-s session_id] -c <ls|mkdir|rm> -p <path>
  gssh -v, --version

Options:
  -socket path         Unix socket path (default: /tmp/gssh.sock)
  -s session_id       Session ID
  -u user             Username
  -h host             Host
  -p port             Port (default: 22)
  -P password         Password
  -i key_path         SSH key path
  -S password         sudo password
  --ask-pass          Ask for password interactively
  --ask-sudo-pass     Ask for sudo password interactively
  -l local            Local port
  -r remote           Remote port
  -R                  Remote port forward (default: local)
  -put                Upload (local -> remote)
  -get                Download (remote -> local)
  -c command          SFTP command (ls, mkdir, rm)
  -p path             Path for SFTP command
  -v, --version       Show version

Examples:
  gssh connect -u admin -h 192.168.1.1 -P password
  gssh exec "ls -la"
  gssh forward -l 8080 -r 80
  gssh forward -l 9000 -r 3000 -R
  gssh scp -put local.txt /home/user/remote.txt
  gssh sftp -c ls -p /home/user
`, version)
}

// Restore terminal on exit
func init() {
	// Setup cleanup to restore terminal state on unexpected exit
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-c
		term.Restore(int(os.Stdin.Fd()), &term.State{})
		os.Exit(1)
	}()
}
