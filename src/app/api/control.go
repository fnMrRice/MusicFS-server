package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/core/lifecycle"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

const controlProtocol = "musicfs.control.v1"
const controlHeartbeatTimeout = 30 * time.Second

type controlHub struct {
	mu          sync.Mutex
	wait        sync.WaitGroup
	closing     bool
	connections map[*controlConnection]struct{}
	plugins     *plugincontrol.Manager
	lifecycle   *lifecycle.Manager
	tasks       tasksAPI
}

type controlConnection struct {
	server    *Server
	conn      *websocket.Conn
	request   *http.Request
	ctx       context.Context
	cancel    context.CancelFunc
	out       chan any
	jobs      chan controlRequest
	leaseJobs chan controlRequest
	mu        sync.Mutex
	pending   map[string]bool
	activity  map[string]struct{} // 由 controlHub.mu 保护。
	downloads downloadChanges     // 由 controlHub.mu 保护。
	taskView  *taskSubscription   // 由 controlHub.mu 保护。
	taskWake  chan struct{}
}

// CloseControl 取消控制命令并主动关闭被 HTTP 服务接管的长连接。
func (s *Server) CloseControl() {
	s.control.mu.Lock()
	s.control.closing = true
	connections := make([]*websocket.Conn, 0, len(s.control.connections))
	for c := range s.control.connections {
		c.cancel()
		if c.conn != nil {
			connections = append(connections, c.conn)
		}
	}
	s.control.mu.Unlock()
	// 关闭网络连接时不持有全局锁，慢客户端不会阻塞其他会话。
	for _, conn := range connections {
		_ = conn.CloseNow()
	}
}

// WaitControl 等待取消后的控制命令退出；调用方必须先调用 CloseControl。
func (s *Server) WaitControl() { s.control.wait.Wait() }

func (s *Server) openControl(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" || !s.options.Auth.OriginAllowed(r.Header.Get("Origin")) {
		return domain.Fail("ACCESS_DENIED", "Control origin or URL is not allowed")
	}
	if !slices.ContainsFunc(strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ","), func(value string) bool { return strings.TrimSpace(value) == controlProtocol }) {
		return domain.Fail("INVALID_ARGUMENT", "Control subprotocol is required")
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &controlConnection{server: s, request: r, ctx: ctx, cancel: cancel,
		out: make(chan any, 32), jobs: make(chan controlRequest, 8), leaseJobs: make(chan controlRequest, 8),
		pending: map[string]bool{}, activity: map[string]struct{}{}, taskWake: make(chan struct{}, 1)}
	s.control.mu.Lock()
	if s.control.closing || len(s.control.connections) >= 8 {
		s.control.mu.Unlock()
		return domain.Fail("RATE_LIMITED", "Control connections are unavailable")
	}
	s.control.connections[c] = struct{}{}
	s.control.wait.Add(1)
	s.control.mu.Unlock()
	defer func() {
		s.control.mu.Lock()
		delete(s.control.connections, c)
		s.control.mu.Unlock()
		s.control.wait.Done()
	}()
	// Origin 已由部署配置精确验证，允许配置中的跨主机代理入口。
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{controlProtocol}, InsecureSkipVerify: true})
	if err != nil {
		return nil
	}
	defer conn.CloseNow()
	s.control.mu.Lock()
	c.conn = conn
	closing := s.control.closing
	s.control.mu.Unlock()
	if closing {
		return nil
	}
	conn.SetReadLimit(MaxRequestBytes)
	if !c.authenticate() {
		return nil
	}
	c.send(struct {
		Type                string `json:"type"`
		InstanceID          string `json:"instanceId"`
		HeartbeatIntervalMs int    `json:"heartbeatIntervalMs"`
		HeartbeatTimeoutMs  int    `json:"heartbeatTimeoutMs"`
	}{"ready", s.options.InstanceID, 10000, 30000})
	var workers sync.WaitGroup
	workers.Go(c.writeLoop)
	workers.Go(func() { c.commandLoop(c.jobs) })
	workers.Go(func() { c.commandLoop(c.leaseJobs) })
	workers.Go(c.eventLoop)
	workers.Go(c.taskSnapshotLoop)
	c.readLoop()
	c.cancel()
	_ = conn.CloseNow()
	workers.Wait()
	return nil
}

func (c *controlConnection) authenticate() bool {
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	kind, data, err := c.conn.Read(ctx)
	var message struct {
		Type string `json:"type"`
	}
	if err != nil {
		return false
	}
	if kind != websocket.MessageText || !controlDecode(data, &message) || message.Type != "auth" {
		_ = c.conn.Close(websocket.StatusPolicyViolation, "Invalid control authentication")
		return false
	}
	return true
}
