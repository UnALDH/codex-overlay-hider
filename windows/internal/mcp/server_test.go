package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

func TestMCPProtocolNegotiationNullIDNotificationAndLimit(t *testing.T) {
	var calls []string
	srv := NewServer(func(name string, args map[string]any) (any, bool) {
		calls = append(calls, name)
		return version.StatusResponse{
			OK:      true,
			Running: true,
			State:   "IDLE",
			Version: version.Version,
		}, true
	})

	lines := []string{
		// 1. 协议版本协商（带 UTF-8 BOM，模拟 Windows PowerShell 宿主）
		"\xEF\xBB\xBF" + `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
		// 2. notification（无 id），绝不可产生响应行
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		// 3. 显式 id: null（有 id 键），必须产生响应行且 id 为 null
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`,
		// 4. 工具列表
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		// 5. 逐一调用全部 6 个工具
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"overlay_status"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"overlay_hide"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"overlay_show"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"overlay_toggle"}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"overlay_restore"}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"overlay_diagnose"}}`,
		// 6. 超过 1 MiB 单行保护
		`{"jsonrpc":"2.0","id":9,"method":"ping","pad":"` + strings.Repeat("a", MaxLineBytes+128) + `"}`,
		// 7. 超长行之后仍可正常处理下一条请求
		`{"jsonrpc":"2.0","id":10,"method":"ping"}`,
		// 8. 非法 id 类型（bool / object）应返回 -32600
		`{"jsonrpc":"2.0","id":true,"method":"ping"}`,
	}

	var out bytes.Buffer
	if err := srv.Serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	respLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 13 条输入中只有 notification 不响应 -> 共 12 条响应。
	if len(respLines) != 12 {
		t.Fatalf("expected 12 responses (notification skipped), got %d", len(respLines))
	}

	// 验证 initialize 协议协商版本
	var initResp struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(respLines[0]), &initResp); err != nil {
		t.Fatalf("decode init resp failed: %v", err)
	}
	if initResp.Result.ProtocolVersion != "2025-11-25" {
		t.Fatalf("unexpected negotiated protocolVersion: %q", initResp.Result.ProtocolVersion)
	}

	// 验证显式 id: null 返回
	var nullResp map[string]any
	if err := json.Unmarshal([]byte(respLines[1]), &nullResp); err != nil {
		t.Fatalf("decode null id resp failed: %v", err)
	}
	if _, ok := nullResp["id"]; !ok || nullResp["id"] != nil {
		t.Fatalf("expected explicit id:null response, got %v", respLines[1])
	}

	// 验证工具列表数量 == 6
	var listResp struct {
		Result struct {
			Tools []toolSpec `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(respLines[2]), &listResp); err != nil {
		t.Fatalf("decode tools/list failed: %v", err)
	}
	if len(listResp.Result.Tools) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(listResp.Result.Tools))
	}

	// 验证超长行返回 -32600 错误
	var tooLongResp struct {
		Error *rpcError `json:"error"`
	}
	if err := json.Unmarshal([]byte(respLines[9]), &tooLongResp); err != nil || tooLongResp.Error == nil || tooLongResp.Error.Code != -32600 {
		t.Fatalf("expected -32600 for oversized line, got %s", respLines[9])
	}

	// 验证超长行后仍能处理 id=10
	var tailResp struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal([]byte(respLines[10]), &tailResp); err != nil || tailResp.ID != 10 {
		t.Fatalf("expected recovery at id=10, got %s", respLines[10])
	}

	// 验证非法 bool id 返回 -32600
	var badIDResp struct {
		Error *rpcError `json:"error"`
	}
	if err := json.Unmarshal([]byte(respLines[11]), &badIDResp); err != nil || badIDResp.Error == nil || badIDResp.Error.Code != -32600 {
		t.Fatalf("expected -32600 for invalid bool id, got %s", respLines[11])
	}

	if len(calls) != 6 {
		t.Fatalf("expected all 6 tool calls executed, got %v", calls)
	}
}
