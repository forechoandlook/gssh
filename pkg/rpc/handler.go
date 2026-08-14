package rpc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"

	"gssh/internal/protocol"
	"gssh/internal/session"
)

type Handler struct {
	manager      *session.Manager
	shutdownFunc func()
	restartFunc  func()
}

func NewHandler(manager *session.Manager) *Handler {
	return &Handler{manager: manager}
}

func (h *Handler) SetShutdownFunc(f func()) { h.shutdownFunc = f }

func (h *Handler) SetRestartFunc(f func()) { h.restartFunc = f }

func (h *Handler) Handle(data []byte) ([]byte, error) {
	var req protocol.Request
	if err := json.Unmarshal(data, &req); err != nil {
		return h.errorResponse(nil, -32700, "Parse error")
	}

	var result interface{}
	var err error

	switch req.Method {
	case "shutdown":
		if h.shutdownFunc != nil {
			go func() { h.shutdownFunc() }()
		}
		result = map[string]string{"status": "shutting down"}

	case "restart":
		if h.restartFunc != nil {
			go func() { h.restartFunc() }()
		}
		result = map[string]string{"status": "restarting"}

	case "connect":
		var params protocol.ConnectParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		result, err = h.manager.ConnectWithJump(params.User, params.Host, params.Port, params.Password, params.KeyPath, params.JumpHost, params.Alias)

	case "disconnect":
		var params protocol.SessionIDParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		err = h.manager.Disconnect(params.SessionID)

	case "remove":
		var params protocol.SessionIDParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		err = h.manager.Remove(params.SessionID)

	case "reconnect":
		var params protocol.ReconnectParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		result, err = h.manager.Reconnect(params.SessionID)

	case "sync":
		var params protocol.SyncParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		result, err = h.manager.Sync(params.SessionID, params.Source, params.Dest, params.IgnorePatterns)

	case "sync_watch":
		var params protocol.SyncWatchParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		result, err = h.manager.SyncWatch(params.SessionID, params.Source, params.Dest, params.Name, params.IgnorePatterns)

	case "sync_list":
		result = h.manager.SyncList()

	case "sync_stop":
		var params protocol.SyncStopParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		err = h.manager.SyncStop(params.Name)

	case "exec":
		var params protocol.ExecParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		// Wait for sync watch if requested
		if params.WaitSync != "" {
			if werr := h.manager.WaitSync(params.WaitSync); werr != nil {
				return h.errorResponse(req.ID, -32000, werr.Error())
			}
		}
		result, err = h.manager.ExecWithStdin(params.SessionID, params.Command, params.Timeout, params.Sudo, params.SudoPassword, params.SudoUser, params.SudoLogin, params.Su, params.SuPassword, params.SuUser, params.SuLogin, params.Stdin)

	case "list":
		result = h.manager.List()

	case "use":
		var params protocol.UseParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		err = h.manager.Use(params.SessionID)

	case "forward":
		var params protocol.ForwardParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		result, err = h.manager.AddForward(params.SessionID, params.Type, params.Local, params.Remote)

	case "forwards":
		result = h.manager.ListForwards()

	case "forward_close":
		var params protocol.ForwardCloseParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		err = h.manager.CloseForward(params.ForwardID)

	case "scp":
		var params protocol.SCPParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return h.errorResponse(req.ID, -32602, "Invalid params")
		}
		result, err = h.manager.SCP(params.SessionID, params.Source, params.Dest, params.IsUpload)

	default:
		return h.errorResponse(req.ID, -32601, fmt.Sprintf("Method not found: %s", req.Method))
	}

	if err != nil {
		return h.errorResponse(req.ID, -32000, err.Error())
	}

	return h.successResponse(req.ID, result)
}

func (h *Handler) successResponse(id interface{}, result interface{}) ([]byte, error) {
	resp := protocol.Response{
		JSONRPC: "2.0",
		Result:  result,
		ID:      id,
	}
	return json.Marshal(resp)
}

func (h *Handler) errorResponse(id interface{}, code int, message string) ([]byte, error) {
	resp := protocol.Response{
		JSONRPC: "2.0",
		Error: &protocol.Error{
			Code:    code,
			Message: message,
		},
		ID: id,
	}
	return json.Marshal(resp)
}

func ServeUnixSocket(manager *session.Manager, socketPath string) error {
	os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("failed to listen on socket: %w", err)
	}
	os.Chmod(socketPath, 0700)
	return serve(manager, listener)
}

func ServeTCP(manager *session.Manager, addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	return serve(manager, listener)
}

func serveTCPListener(manager *session.Manager, listener net.Listener) error {
	return serve(manager, listener)
}

func ServeTCPHandler(handler *Handler, addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	return serveHandler(handler, listener)
}

func serveHandler(handler *Handler, listener net.Listener) error {
	log.Printf("RPC server listening on %s", listener.Addr())
	for {
		conn, err := listener.Accept()
		if err != nil {
			log.Printf("Accept error: %v", err)
			if strings.Contains(err.Error(), "use of closed network connection") {
				return err
			}
			continue
		}
		go handleConnection(conn, handler)
	}
}

func serve(manager *session.Manager, listener net.Listener) error {
	handler := NewHandler(manager)
	log.Printf("RPC server listening on %s", listener.Addr())
	for {
		conn, err := listener.Accept()
		if err != nil {
			log.Printf("Accept error: %v", err)
			if strings.Contains(err.Error(), "use of closed network connection") {
				return err
			}
			continue
		}
		go handleConnection(conn, handler)
	}
}

func handleConnection(conn net.Conn, handler *Handler) {
	defer conn.Close()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), protocol.MaxRPCMessageSize)

	for scanner.Scan() {
		data := scanner.Bytes()
		response, err := handler.Handle(data)
		if err != nil {
			log.Printf("Handle error: %v", err)
			continue
		}

		response = append(response, '\n')
		_, err = conn.Write(response)
		if err != nil {
			log.Printf("Write error: %v", err)
			return
		}
	}
	if err := scanner.Err(); err != nil {
		log.Printf("Read error: %v", err)
	}
}

func HTTPHandler(manager *session.Manager) http.Handler {
	handler := NewHandler(manager)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "Read error", http.StatusBadRequest)
			return
		}

		response, err := handler.Handle(data)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Write(response)
	})
}
