package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

// MaxLineBytes 严格限制单行 JSON-RPC 输入为 1 MiB，防内存耗尽。
const MaxLineBytes = 1 << 20

var supportedProtocols = []string{
	"2025-11-25",
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

// ToolCaller 抽象 MCP 工具实际调用层（生产环境连接 IPC 守护，单测注入 fake）。
type ToolCaller func(name string, args map[string]any) (any, bool)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	HasID   bool            `json:"-"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type toolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func listTools() []toolSpec {
	emptySchema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{},
		"additionalProperties": false,
	}
	return []toolSpec{
		{
			Name:        "overlay_status",
			Description: "查询 Codex 覆盖层隐藏器当前运行状态、策略、UIPI 降级与目标窗口列表。",
			InputSchema: emptySchema,
		},
		{
			Name:        "overlay_hide",
			Description: "启用覆盖层隐藏保护并立即隐藏已匹配的蓝色边框与虚拟鼠标窗口。",
			InputSchema: emptySchema,
		},
		{
			Name:        "overlay_show",
			Description: "暂停覆盖层隐藏并安全恢复所有受管窗口（不误显原本隐藏的窗口）。",
			InputSchema: emptySchema,
		},
		{
			Name:        "overlay_toggle",
			Description: "在隐藏开启与暂停恢复状态之间切换。",
			InputSchema: emptySchema,
		},
		{
			Name:        "overlay_restore",
			Description: "通过四元组 Restore Ledger 对账恢复所有受管覆盖层窗口并暂停隐藏。",
			InputSchema: emptySchema,
		},
		{
			Name:        "overlay_diagnose",
			Description: "导出脱敏诊断快照（不含令牌/密钥或用户名明文路径）。",
			InputSchema: emptySchema,
		},
	}
}

// Server 实现零依赖 stdio JSON-RPC MCP Server。
type Server struct {
	callTool ToolCaller
}

// NewServer 创建 MCP Server。
func NewServer(callTool ToolCaller) *Server {
	return &Server{callTool: callTool}
}

// Serve 在给定的 r/w 上运行 MCP stdio 事件循环，直至 EOF。
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 64*1024)
	bw := bufio.NewWriter(w)

	for {
		line, tooLong, err := readLineBounded(br, MaxLineBytes)
		if tooLong {
			resp := rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32600, Message: "request line exceeds 1 MiB limit"},
			}
			_ = writeJSONLine(bw, resp)
			if errors.Is(err, io.EOF) {
				return nil
			}
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if len(line) == 0 {
			continue
		}
		// 兼容 Windows 宿主（如 PowerShell）在流开头附加的 UTF-8 BOM。
		line = bytes.TrimPrefix(line, []byte{0xEF, 0xBB, 0xBF})
		if len(line) == 0 {
			continue
		}

		req, parseErr := decodeRequest(line)
		if parseErr != nil {
			_ = writeJSONLine(bw, rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			})
			continue
		}
		resp := s.handle(req)
		if resp == nil {
			// notification（无 id 字段）严格不回写响应。
			continue
		}
		if err := writeJSONLine(bw, *resp); err != nil {
			return err
		}
	}
}

func decodeRequest(line []byte) (rpcRequest, error) {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(line, &rawMap); err != nil {
		return rpcRequest{}, err
	}
	var req rpcRequest
	if idRaw, exists := rawMap["id"]; exists {
		req.HasID = true
		req.ID = idRaw
	}
	if jRaw, ok := rawMap["jsonrpc"]; ok {
		_ = json.Unmarshal(jRaw, &req.JSONRPC)
	}
	if mRaw, ok := rawMap["method"]; ok {
		_ = json.Unmarshal(mRaw, &req.Method)
	}
	if pRaw, ok := rawMap["params"]; ok {
		req.Params = pRaw
	}
	return req, nil
}

func (s *Server) handle(req rpcRequest) *rpcResponse {
	// 严格区分 notification（无 "id" 键）与显式 "id": null。
	if !req.HasID {
		return nil
	}
	id := req.ID
	if len(id) == 0 {
		id = json.RawMessage("null")
	} else if !isValidRPCID(id) {
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32600, Message: "invalid json-rpc id type"},
		}
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32600, Message: "invalid json-rpc 2.0 request"},
		}
	}

	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		chosen := "2025-06-18"
		if slices.Contains(supportedProtocols, params.ProtocolVersion) {
			chosen = params.ProtocolVersion
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"protocolVersion": chosen,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    version.AppName,
					"version": version.Version,
				},
			},
		}
	case "ping":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result:  map[string]any{},
		}
	case "tools/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"tools": listTools(),
			},
		}
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      id,
				Error:   &rpcError{Code: -32602, Message: "invalid tools/call params"},
			}
		}
		if !isKnownTool(params.Name) {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      id,
				Error:   &rpcError{Code: -32602, Message: "unknown tool: " + params.Name},
			}
		}
		payload, ok := s.callTool(params.Name, params.Arguments)
		rawText, _ := json.MarshalIndent(payload, "", "  ")
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"content": []map[string]any{
					{
						"type": "text",
						"text": string(rawText),
					},
				},
				"structuredContent": payload,
				"isError":           !ok,
			},
		}
	default:
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func isValidRPCID(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return true
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return true
	}
	var n json.Number
	if json.Unmarshal(trimmed, &n) == nil && trimmed[0] != '"' {
		return true
	}
	return false
}

func isKnownTool(name string) bool {
	for _, t := range listTools() {
		if t.Name == name {
			return true
		}
	}
	return false
}

// readLineBounded 严格按字节读取一行并在超过上限时丢弃剩余字节直到换行。
func readLineBounded(br *bufio.Reader, maxBytes int) ([]byte, bool, error) {
	var buf []byte
	tooLong := false
	for {
		frag, err := br.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(frag) > maxBytes {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, frag...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if tooLong {
				return nil, true, err
			}
			trimmed := trimCRLF(buf)
			if len(trimmed) > 0 && errors.Is(err, io.EOF) {
				return trimmed, false, nil
			}
			return trimmed, false, err
		}
		if tooLong {
			return nil, true, nil
		}
		return trimCRLF(buf), false, nil
	}
}

func trimCRLF(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func writeJSONLine(bw *bufio.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if _, err := bw.Write(data); err != nil {
		return err
	}
	return bw.Flush()
}
