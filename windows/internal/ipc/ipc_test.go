package ipc

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/win32"
)

func TestIPCScopeNameContainsNoPlainSID(t *testing.T) {
	name, err := DefaultPipeName()
	if err != nil {
		t.Fatalf("DefaultPipeName failed: %v", err)
	}
	if !strings.HasPrefix(name, `\\.\pipe\codex-overlay-hider-`) {
		t.Fatalf("unexpected pipe name format: %s", name)
	}
	if strings.Contains(name, "S-1-5-") {
		t.Fatalf("pipe name should hash SessionId+SID rather than exposing plain SID: %s", name)
	}
}

func TestIPCConcurrentAndStalledClientTimeoutProtection(t *testing.T) {
	pipeName := fmt.Sprintf(`\\.\pipe\codex-overlay-hider-test-%d`, time.Now().UnixNano())
	srv, err := NewServer(pipeName, func(req Request, clientPID uint32) version.StatusResponse {
		return version.StatusResponse{
			OK:      true,
			Running: true,
			State:   "IDLE",
			Message: "echo:" + req.Cmd,
			PID:     int(clientPID),
			Version: version.Version,
		}
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	srv.SetIOTimeout(300)
	if err := srv.Start(); err != nil {
		t.Fatalf("Server.Start failed: %v", err)
	}
	defer srv.Close()

	// 启动 3 个“连上不发数据”的卡死客户端，验证服务端绝不被挂死。
	stalled := make([]uintptr, 0, 3)
	for range 3 {
		var h uintptr
		var code uint32
		deadline := time.Now().Add(500 * time.Millisecond)
		for {
			h, code = win32.OpenNamedPipeClient(pipeName)
			if code == win32.ERROR_SUCCESS || code != win32.ERROR_PIPE_BUSY || time.Now().After(deadline) {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if code != win32.ERROR_SUCCESS {
			t.Fatalf("open stalled client failed code=%d", code)
		}
		stalled = append(stalled, h)
	}
	defer func() {
		for _, h := range stalled {
			win32.CloseHandle(h)
		}
	}()

	// 同时并发 8 个正常客户端请求，必须全部在短时间内成功返回。
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	start := time.Now()
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			resp, err := Send(pipeName, Request{Cmd: "status"}, 1500*time.Millisecond)
			if err != nil {
				errCh <- fmt.Errorf("client %d failed: %w", idx, err)
				return
			}
			if !resp.OK || resp.Message != "echo:status" || resp.Version != version.Version {
				errCh <- fmt.Errorf("client %d unexpected resp: %+v", idx, resp)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatal(e)
	}
	if elapsed := time.Since(start); elapsed > 1200*time.Millisecond {
		t.Fatalf("normal clients were delayed by stalled clients: %s", elapsed)
	}
}
