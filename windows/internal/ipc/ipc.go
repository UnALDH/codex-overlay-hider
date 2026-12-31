package ipc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/win32"
)

const (
	// MaxMessageBytes 单条 IPC 请求/响应上限 256 KiB。
	MaxMessageBytes = 256 * 1024
	// DefaultIOTimeoutMs 管道单次读/写超时（绝不因挂死客户端拖死守护）。
	DefaultIOTimeoutMs uint32 = 2000
	// MaxConcurrentClients 最大并发管道会话数。
	MaxConcurrentClients = 16
)

// Request 表示客户端向守护发送的 JSON 行命令。
type Request struct {
	Cmd      string `json:"cmd"`
	Strategy string `json:"strategy,omitempty"`
	Hotkey   string `json:"hotkey,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"`
}

// Handler 处理单条 IPC 请求并返回统一响应结构。
type Handler func(req Request, clientPID uint32) version.StatusResponse

// ComputeScopeHash 计算按 SessionId + CurrentUserSID 隔离的短哈希。
func ComputeScopeHash() (string, error) {
	sessID, err := win32.CurrentSessionID()
	if err != nil {
		return "", err
	}
	userSID, err := win32.CurrentUserSID()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", sessID, userSID)))
	return hex.EncodeToString(sum[:8]), nil
}

// DefaultPipeName 返回当前会话与当前用户专属的命名管道路径。
func DefaultPipeName() (string, error) {
	hash, err := ComputeScopeHash()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`\\.\pipe\%s-%s`, version.AppName, hash), nil
}

// DefaultMutexName 返回当前会话与当前用户专属的单实例互斥体名称。
func DefaultMutexName() (string, error) {
	hash, err := ComputeScopeHash()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`Local\%s-%s`, version.AppName, hash), nil
}

// Server 实现带 SDDL DACL、拒绝远程连接、并发且 Overlapped 超时保护的命名管道服务端。
type Server struct {
	pipeName  string
	userSID   string
	handler   Handler
	ioTimeout uint32
	closed    atomic.Bool
	wg        sync.WaitGroup
	sem       chan struct{}
	sd        uintptr
}

// NewServer 创建 IPC 服务端实例。若 pipeName 为空则自动按 SessionId+UserSID 派生。
func NewServer(pipeName string, handler Handler) (*Server, error) {
	userSID, err := win32.CurrentUserSID()
	if err != nil {
		return nil, err
	}
	if pipeName == "" {
		pipeName, err = DefaultPipeName()
		if err != nil {
			return nil, err
		}
	}
	sd, err := win32.CreatePipeSecurityDescriptor(userSID)
	if err != nil {
		return nil, err
	}
	return &Server{
		pipeName:  pipeName,
		userSID:   userSID,
		handler:   handler,
		ioTimeout: DefaultIOTimeoutMs,
		sem:       make(chan struct{}, MaxConcurrentClients),
		sd:        sd,
	}, nil
}

// PipeName 返回监听中的管道名称。
func (s *Server) PipeName() string { return s.pipeName }

// SetIOTimeout 设置单连接读写超时毫秒数（便于单测快速验证超时保护）。
func (s *Server) SetIOTimeout(timeoutMs uint32) {
	if timeoutMs > 0 {
		s.ioTimeout = timeoutMs
	}
}

var (
	// ErrAccessDenied 表示连接命名管道时被操作系统安全边界拒绝（例如守护已以管理员权限运行）。
	ErrAccessDenied = errors.New("ipc_access_denied")
)

// Start 在后台 goroutine 启动并发监听池（4 槽位），降低突发连接遇到 ERROR_PIPE_BUSY 的概率。
func (s *Server) Start() error {
	const listeners = 4
	initial := make([]uintptr, 0, listeners)
	for i := range listeners {
		hPipe, err := win32.OpenNamedPipeServer(s.pipeName, s.sd, i == 0)
		if err != nil {
			for _, h := range initial {
				win32.CloseHandle(h)
			}
			if s.sd != 0 {
				win32.LocalFree(s.sd)
				s.sd = 0
			}
			return err
		}
		initial = append(initial, hPipe)
	}
	for _, h := range initial {
		s.wg.Add(1)
		go s.acceptLoop(h)
	}
	return nil
}

func (s *Server) acceptLoop(initialPipe uintptr) {
	defer s.wg.Done()
	hPipe := initialPipe
	for {
		if s.closed.Load() {
			if hPipe != 0 {
				win32.CloseHandle(hPipe)
			}
			return
		}
		if hPipe == 0 {
			var err error
			hPipe, err = win32.OpenNamedPipeServer(s.pipeName, s.sd, false)
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			}
		}

		ev, err := win32.CreateManualEvent()
		if err != nil {
			win32.CloseHandle(hPipe)
			hPipe = 0
			time.Sleep(50 * time.Millisecond)
			continue
		}
		ol := win32.OVERLAPPED{HEvent: ev}
		connected, code := win32.ConnectNamedPipeOverlapped(hPipe, &ol)
		pending := false
		if !connected {
			if code == win32.ERROR_PIPE_CONNECTED {
				connected = true
			} else if code == win32.ERROR_IO_PENDING {
				pending = true
				// 分段等待以便响应 Close() 优雅退出。
				for !s.closed.Load() {
					w := win32.WaitForSingleObject(ev, 100)
					if w == win32.WAIT_OBJECT_0 {
						connected = true
						pending = false
						break
					}
					if w == win32.WAIT_FAILED {
						break
					}
				}
				if pending {
					// 必须取消并等待重叠 IO 彻底结束，避免内核写回已释放栈上的 ol。
					win32.CancelAndWaitOverlapped(hPipe, &ol)
				}
			}
		}
		win32.CloseHandle(ev)

		if !connected || s.closed.Load() {
			win32.CloseHandle(hPipe)
			hPipe = 0
			if s.closed.Load() {
				return
			}
			continue
		}

		conn := hPipe
		hPipe = 0 // 立刻腾出下一轮监听句柄，绝不被当前客户端阻塞！

		select {
		case s.sem <- struct{}{}:
			s.wg.Add(1)
			go func(h uintptr) {
				defer s.wg.Done()
				defer func() { <-s.sem }()
				s.handleConn(h)
			}(conn)
		default:
			// 并发已满，快速拒绝防止资源耗尽。
			resp := version.StatusResponse{
				OK:      false,
				Running: true,
				Version: version.Version,
				Error:   "server_busy",
			}
			s.writeResponse(conn, resp)
			win32.DisconnectNamedPipe(conn)
			win32.CloseHandle(conn)
		}
	}
}

func (s *Server) handleConn(hPipe uintptr) {
	defer func() {
		win32.DisconnectNamedPipe(hPipe)
		win32.CloseHandle(hPipe)
	}()

	clientPID := win32.GetNamedPipeClientProcessId(hPipe)
	line, err := readLineWithTimeout(hPipe, s.ioTimeout, MaxMessageBytes)
	if err != nil {
		// 客户端连上不发数据或超长输入：静默断开，绝不拖累其他客户端或守护主循环。
		if !errors.Is(err, errTimeout) && !errors.Is(err, errEOF) {
			s.writeResponse(hPipe, version.StatusResponse{
				OK:      false,
				Running: true,
				Version: version.Version,
				Error:   err.Error(),
			})
		}
		return
	}

	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		s.writeResponse(hPipe, version.StatusResponse{
			OK:      false,
			Running: true,
			Version: version.Version,
			Error:   "invalid_json_request",
		})
		return
	}

	resp := s.handler(req, clientPID)
	if resp.Version == "" {
		resp.Version = version.Version
	}
	s.writeResponse(hPipe, resp)
}

func (s *Server) writeResponse(hPipe uintptr, resp version.StatusResponse) {
	data, err := json.Marshal(resp)
	if err != nil {
		return
	}
	data = append(data, '\n')
	_ = writeAllWithTimeout(hPipe, data, s.ioTimeout)
}

// Close 停止接受新连接并等待现有处理线程结束，释放安全描述符。
func (s *Server) Close() {
	if s.closed.Swap(true) {
		return
	}
	s.wg.Wait()
	if s.sd != 0 {
		win32.LocalFree(s.sd)
		s.sd = 0
	}
}

var (
	errTimeout  = errors.New("pipe_io_timeout")
	errEOF      = errors.New("pipe_eof")
	errTooLarge = errors.New("message_too_large")
)

func readLineWithTimeout(hPipe uintptr, timeoutMs uint32, maxBytes int) ([]byte, error) {
	ev, err := win32.CreateManualEvent()
	if err != nil {
		return nil, err
	}
	defer win32.CloseHandle(ev)

	ol := win32.OVERLAPPED{HEvent: ev}
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	var out bytes.Buffer
	buf := make([]byte, 4096)

	for {
		remain := time.Until(deadline)
		if remain <= 0 {
			return nil, errTimeout
		}
		waitMs := uint32(remain.Milliseconds())
		if waitMs == 0 {
			waitMs = 1
		}
		n, code := win32.ReadFileOverlapped(hPipe, buf, &ol, waitMs)
		if code == win32.ERROR_TIMEOUT {
			return nil, errTimeout
		}
		if code == win32.ERROR_BROKEN_PIPE || code == win32.ERROR_NO_DATA {
			if out.Len() == 0 {
				return nil, errEOF
			}
			return out.Bytes(), nil
		}
		if code != win32.ERROR_SUCCESS && code != win32.ERROR_MORE_DATA {
			return nil, fmt.Errorf("pipe read error code=%d", code)
		}
		if n == 0 {
			if out.Len() == 0 {
				return nil, errEOF
			}
			return out.Bytes(), nil
		}
		chunk := buf[:n]
		if idx := bytes.IndexByte(chunk, '\n'); idx >= 0 {
			if out.Len()+idx > maxBytes {
				return nil, errTooLarge
			}
			out.Write(chunk[:idx])
			return bytes.TrimRight(out.Bytes(), "\r"), nil
		}
		if out.Len()+len(chunk) > maxBytes {
			return nil, errTooLarge
		}
		out.Write(chunk)
	}
}

func writeAllWithTimeout(hPipe uintptr, data []byte, timeoutMs uint32) error {
	ev, err := win32.CreateManualEvent()
	if err != nil {
		return err
	}
	defer win32.CloseHandle(ev)

	ol := win32.OVERLAPPED{HEvent: ev}
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	for len(data) > 0 {
		remain := time.Until(deadline)
		if remain <= 0 {
			return errTimeout
		}
		waitMs := uint32(remain.Milliseconds())
		if waitMs == 0 {
			waitMs = 1
		}
		n, code := win32.WriteFileOverlapped(hPipe, data, &ol, waitMs)
		if code == win32.ERROR_TIMEOUT {
			return errTimeout
		}
		if code != win32.ERROR_SUCCESS {
			return fmt.Errorf("pipe write error code=%d", code)
		}
		data = data[n:]
	}
	return nil
}

// Send 向指定命名管道发送单条命令并等待 JSON 响应（带连接与读写超时）。
func Send(pipeName string, req Request, timeout time.Duration) (version.StatusResponse, error) {
	if pipeName == "" {
		var err error
		pipeName, err = DefaultPipeName()
		if err != nil {
			return version.StatusResponse{}, err
		}
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)

	var hPipe uintptr
	var lastCode uint32
	for {
		var code uint32
		hPipe, code = win32.OpenNamedPipeClient(pipeName)
		if code == win32.ERROR_SUCCESS {
			break
		}
		lastCode = code
		if code == win32.ERROR_ACCESS_DENIED {
			return version.StatusResponse{}, fmt.Errorf("%w: connect pipe failed code=%d", ErrAccessDenied, lastCode)
		}
		if code != win32.ERROR_PIPE_BUSY || time.Now().After(deadline) {
			return version.StatusResponse{}, fmt.Errorf("connect pipe failed code=%d", lastCode)
		}
		time.Sleep(25 * time.Millisecond)
	}
	defer win32.CloseHandle(hPipe)

	payload, err := json.Marshal(req)
	if err != nil {
		return version.StatusResponse{}, err
	}
	payload = append(payload, '\n')

	remainMs := uint32(max(time.Until(deadline).Milliseconds(), 200))
	if err := writeAllWithTimeout(hPipe, payload, remainMs); err != nil {
		return version.StatusResponse{}, err
	}
	remainMs = uint32(max(time.Until(deadline).Milliseconds(), 200))
	line, err := readLineWithTimeout(hPipe, remainMs, MaxMessageBytes*4)
	if err != nil {
		return version.StatusResponse{}, err
	}
	var resp version.StatusResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return version.StatusResponse{}, fmt.Errorf("invalid response json: %w", err)
	}
	return resp, nil
}
