package client

import (
	"crypto/rand"
	"crypto/rsa"
	"io"
	"net"
	"strconv"
	"testing"
	"os"

	"golang.org/x/crypto/ssh"
)

func generatePrivateKey() (ssh.Signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
}

func startDummySSHServer(t *testing.T) (string, int, func()) {
	t.Helper()

	config := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == "testuser" && string(pass) == "testpass" {
				return nil, nil
			}
			return nil, ssh.ErrNoAuth
		},
	}

	signer, err := generatePrivateKey()
	if err != nil {
		t.Fatalf("failed to generate private key: %v", err)
	}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen on port: %v", err)
	}

	host, portStr, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("failed to split host port: %v", err)
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("failed to parse port: %v", err)
	}

	go func() {
		for {
			nConn, err := listener.Accept()
			if err != nil {
				return
			}

			go func() {
				serverConn, chans, reqs, err := ssh.NewServerConn(nConn, config)
				if err != nil {
					return
				}

				go ssh.DiscardRequests(reqs)

				for newChannel := range chans {
					if newChannel.ChannelType() == "direct-tcpip" {
						channel, requests, err := newChannel.Accept()
						if err != nil {
							continue
						}
						go ssh.DiscardRequests(requests)
						go func(c ssh.Channel, conn ssh.Conn, extra []byte) {
							defer c.Close()
							type channelOpenDirectMsg struct {
								Raddr string
								Rport uint32
								Laddr string
								Lport uint32
							}
							var msg channelOpenDirectMsg
							if err := ssh.Unmarshal(extra, &msg); err != nil {
								return
							}

							targetAddr := net.JoinHostPort(msg.Raddr, strconv.Itoa(int(msg.Rport)))
							targetConn, err := net.Dial("tcp", targetAddr)
							if err != nil {
								return
							}
							defer targetConn.Close()

							go func() {
								io.Copy(c, targetConn)
								c.CloseWrite()
							}()
							io.Copy(targetConn, c)
						}(channel, serverConn, newChannel.ExtraData())
						continue
					}

					if newChannel.ChannelType() != "session" {
						newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
						continue
					}

					channel, requests, err := newChannel.Accept()
					if err != nil {
						continue
					}

					go func() {
						defer channel.Close()
						for req := range requests {
							if req.Type == "exec" {
								if req.WantReply {
									req.Reply(true, nil)
								}
								channel.Write([]byte("mock output"))
								channel.SendRequest("exit-status", false, ssh.Marshal(struct{ uint32 }{0}))
								return
							} else if req.Type == "pty-req" {
								if req.WantReply {
									req.Reply(true, nil)
								}
							} else if req.Type == "env" {
								if req.WantReply {
									req.Reply(true, nil)
								}
							} else if req.Type == "subsystem" && len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp" {
                                if req.WantReply {
                                    // mock reject subsystem to prevent hangs
                                    req.Reply(false, nil)
                                }
                                return
                            } else {
                                if req.WantReply {
                                    req.Reply(false, nil)
                                }
                            }
						}
					}()
				}

				_ = serverConn
			}()
		}
	}()

	cleanup := func() {
		listener.Close()
	}

	return host, port, cleanup
}

func TestExec(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	c, err := Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer c.Close()

	out, _, code, err := c.Exec("echo hello")
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if out != "mock output" {
		t.Errorf("expected 'mock output', got %q", out)
	}
	if code != 0 {
		t.Errorf("expected code 0, got %d", code)
	}
}

func TestLocalForward(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	c, err := Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer c.Close()

	l, err := c.LocalForward(0, 8080)
	if err == nil {
		l.Close()
	}
}

func TestNewSFTPClientFail(t *testing.T) {
	host, port, cleanup := startDummySSHServer(t)
	defer cleanup()

	c, err := Connect("testuser", host, port, "testpass", "")
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer c.Close()

	// dummy server does not support subsystem "sftp" so it will be rejected, giving an error
	s, err := c.NewSFTPClient()
	if err == nil {
		s.Close()
		t.Errorf("expected NewSFTPClient to fail, got success")
	}
}

func TestUploadFileFail(t *testing.T) {
    s := &SFTPClient{
        Client: nil,
    }
    _, err := s.uploadFile("/non/existent/file", "/tmp/remote_dest")
    if err == nil {
        t.Errorf("expected error, got nil")
    }
}

func TestUploadProgressFail(t *testing.T) {
    s := &SFTPClient{
        Client: nil,
    }
    _, err := s.uploadWithProgress("/non/existent/file", "/tmp/remote_dest", func(int64) {})
    if err == nil {
        t.Errorf("expected error, got nil")
    }
}

type dummyWriter struct {
    written int
}

func (dw *dummyWriter) Write(p []byte) (n int, err error) {
    dw.written += len(p)
    return len(p), nil
}

func TestProgressWriter(t *testing.T) {
    dw := &dummyWriter{}
    pw := &progressWriter{
        w: dw,
        progress: func(n int64) {},
        total: 100,
    }
    n, err := pw.Write([]byte("hello"))
    if err != nil {
        t.Errorf("unexpected error: %v", err)
    }
    if n != 5 {
        t.Errorf("expected 5 bytes, got %d", n)
    }
    if pw.written != 5 {
        t.Errorf("expected 5 bytes written, got %d", pw.written)
    }
}

func TestExecEnvTerm(t *testing.T) {
    host, port, cleanup := startDummySSHServer(t)
    defer cleanup()

    c, err := Connect("testuser", host, port, "testpass", "")
    if err != nil {
        t.Fatalf("Connect failed: %v", err)
    }
    defer c.Close()

    // Unset TERM to trigger default logic
    oldTerm, termSet := os.LookupEnv("TERM")
    os.Unsetenv("TERM")
    defer func() {
        if termSet {
            os.Setenv("TERM", oldTerm)
        } else {
            os.Unsetenv("TERM")
        }
    }()

    _, _, _, _ = c.Exec("echo hello")
}

func TestConnectViaJump(t *testing.T) {
	jumpHost, jumpPort, cleanupJump := startDummySSHServer(t)
	defer cleanupJump()

	targetHost, targetPort, cleanupTarget := startDummySSHServer(t)
	defer cleanupTarget()

	// Both dummy servers require user: "testuser", pass: "testpass"
	c, err := ConnectViaJump(
		"testuser", jumpHost, jumpPort, "testpass", "",
		"testuser", targetHost, targetPort, "testpass", "",
	)
	if err != nil {
		t.Fatalf("ConnectViaJump failed: %v", err)
	}
	defer c.Close()

	// Execute a command to verify the connection is alive
	out, _, code, err := c.Exec("echo hello")
	if err != nil {
		t.Fatalf("Exec on target via jump failed: %v", err)
	}
	if out != "mock output" {
		t.Errorf("expected 'mock output', got %q", out)
	}
	if code != 0 {
		t.Errorf("expected code 0, got %d", code)
	}
}
