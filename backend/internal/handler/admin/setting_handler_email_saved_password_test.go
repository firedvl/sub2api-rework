//go:build unit

package admin

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// loginRecordingSMTPServer accepts every login and remembers it as "username:password".
type loginRecordingSMTPServer struct {
	port int

	mu     sync.Mutex
	logins []string
}

func startLoginRecordingSMTPServer(t *testing.T) *loginRecordingSMTPServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := &loginRecordingSMTPServer{port: listener.Addr().(*net.TCPAddr).Port}

	var wg sync.WaitGroup
	t.Cleanup(func() {
		_ = listener.Close()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { _ = conn.Close() }()
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				srv.serve(conn)
			}()
		}
	}()
	return srv
}

func (srv *loginRecordingSMTPServer) serve(conn net.Conn) {
	reader := bufio.NewReader(conn)
	reply := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	reply("220 test ESMTP")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		switch command, argument, _ := strings.Cut(strings.TrimSpace(line), " "); strings.ToUpper(command) {
		case "EHLO", "HELO":
			reply("250-test")
			reply("250 AUTH PLAIN")
		case "AUTH":
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(argument, "PLAIN "))
			parts := strings.Split(string(raw), "\x00")
			srv.mu.Lock()
			srv.logins = append(srv.logins, strings.Join(parts[1:], ":"))
			srv.mu.Unlock()
			reply("235 ok")
		case "DATA":
			reply("354 go ahead")
			for err == nil && strings.TrimSpace(line) != "." {
				line, err = reader.ReadString('\n')
			}
			reply("250 ok")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

func (srv *loginRecordingSMTPServer) seen() []string {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return append([]string(nil), srv.logins...)
}

func TestSMTPTestsSendTheSavedPasswordOnlyToTheSavedHost(t *testing.T) {
	const otherHost = "mail.example.com"
	tests := []struct {
		name      string
		savedHost string
		body      map[string]any
		wantCode  int
		wantLogin []string
	}{
		{
			name:      "another host without a password",
			savedHost: otherHost,
			body:      map[string]any{"smtp_host": "127.0.0.1"},
			wantCode:  http.StatusBadRequest,
		},
		{
			name:      "another host with the saved username and no password",
			savedHost: otherHost,
			body:      map[string]any{"smtp_host": "127.0.0.1", "smtp_username": "saved-user", "smtp_password": "  "},
			wantCode:  http.StatusBadRequest,
		},
		{
			name:      "another host with its own password",
			savedHost: otherHost,
			body:      map[string]any{"smtp_host": "127.0.0.1", "smtp_password": "typed-password"},
			wantCode:  http.StatusOK,
			wantLogin: []string{"saved-user:typed-password"},
		},
		{
			name:      "the saved host",
			savedHost: "127.0.0.1",
			body:      map[string]any{"smtp_host": " 127.0.0.1 ", "smtp_username": "saved-user"},
			wantCode:  http.StatusOK,
			wantLogin: []string{"saved-user:saved-password"},
		},
		{
			name:      "the saved host in other letter case",
			savedHost: "LocalHost",
			body:      map[string]any{"smtp_host": "localhost"},
			wantCode:  http.StatusOK,
			wantLogin: []string{"saved-user:saved-password"},
		},
		{
			name:      "no host in the request",
			savedHost: "127.0.0.1",
			body:      map[string]any{},
			wantCode:  http.StatusOK,
			wantLogin: []string{"saved-user:saved-password"},
		},
	}
	endpoints := map[string]func(*SettingHandler) gin.HandlerFunc{
		"test-smtp":       func(h *SettingHandler) gin.HandlerFunc { return h.TestSMTPConnection },
		"send-test-email": func(h *SettingHandler) gin.HandlerFunc { return h.SendTestEmail },
	}

	gin.SetMode(gin.TestMode)
	for endpoint, handler := range endpoints {
		for _, tt := range tests {
			t.Run(endpoint+"/"+tt.name, func(t *testing.T) {
				server := startLoginRecordingSMTPServer(t)
				repo := &settingHandlerRepoStub{values: map[string]string{
					service.SettingKeySMTPHost:     tt.savedHost,
					service.SettingKeySMTPPort:     "2525",
					service.SettingKeySMTPUsername: "saved-user",
					service.SettingKeySMTPPassword: "saved-password",
					service.SettingKeySMTPFrom:     "noreply@example.com",
				}}
				h := NewSettingHandler(
					service.NewSettingService(repo, &config.Config{}),
					service.NewEmailService(repo, nil),
					nil, nil, nil, nil, nil,
				)

				payload := map[string]any{"email": "admin@example.com", "smtp_port": server.port}
				for key, value := range tt.body {
					payload[key] = value
				}
				raw, err := json.Marshal(payload)
				require.NoError(t, err)
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(raw)))
				c.Request.Header.Set("Content-Type", "application/json")

				handler(h)(c)

				require.Equal(t, tt.wantLogin, server.seen())
				require.Equal(t, tt.wantCode, rec.Code, rec.Body.String())
				if tt.wantCode == http.StatusBadRequest {
					require.Contains(t, rec.Body.String(), "SMTP_PASSWORD_REQUIRED")
				}
			})
		}
	}
}
