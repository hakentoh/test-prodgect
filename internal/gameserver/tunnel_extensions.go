package gameserver

import (
	"context"
	"encoding/json"
	"errors"

	"rf4server/internal/tunnel"
)

// RPCExecutor handles an extension request received over the authenticated
// gateway tunnel. Core does not interpret method names or payloads.
// Calls may overlap. Respect ctx cancellation on disconnect or shutdown:
// Serve waits for every executor to finish before releasing host resources.
type RPCExecutor interface {
	ExecuteRPC(context.Context, tunnel.RPCRequest) (json.RawMessage, error)
}

// SetRPCExecutor installs the optional tunnel RPC handler before Serve.
func (s *Server) SetRPCExecutor(executor RPCExecutor) {
	s.tunnelExtMu.Lock()
	s.rpcExecutor = executor
	s.tunnelExtMu.Unlock()
}

func (s *Server) handleTunnelRPC(ctx context.Context, c *tunnel.Conn, attempt uint64, payload []byte) {
	if ctx.Err() != nil {
		return
	}
	var request tunnel.RPCRequest
	var response tunnel.RPCResponse
	if err := json.Unmarshal(payload, &request); err != nil {
		response.Error = "invalid_rpc_request"
	} else {
		response = s.executeTunnelRPC(ctx, request)
	}
	if ctx.Err() != nil {
		return
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		// 扩展返回非法 JSON 时保留请求编号，让网关立即结束本次等待。
		encoded, _ = json.Marshal(tunnel.RPCResponse{ID: request.ID, Error: "invalid_rpc_result"})
	}
	err = c.WriteRecordContext(ctx, tunnel.TypeRPCResponse, attempt, encoded)
	if errors.Is(err, tunnel.ErrPayloadTooLarge) {
		// 超长结果在写帧头前被拒绝，可在同一条连接上回传紧凑错误。
		encoded, _ = json.Marshal(tunnel.RPCResponse{ID: request.ID, Error: "rpc_result_too_large"})
		err = c.WriteRecordContext(ctx, tunnel.TypeRPCResponse, attempt, encoded)
	}
	if err != nil && ctx.Err() == nil {
		s.log.Warn("隧道 RPC 响应发送失败", "err", err)
	}
}

func (s *Server) executeTunnelRPC(ctx context.Context, request tunnel.RPCRequest) (response tunnel.RPCResponse) {
	response.ID = request.ID
	s.tunnelExtMu.RLock()
	executor := s.rpcExecutor
	s.tunnelExtMu.RUnlock()
	if executor == nil {
		response.Error = "rpc_executor_unavailable"
		return response
	}
	defer func() {
		if r := recover(); r != nil {
			logExtensionPanic(s.log, "ExecuteRPC", r)
			response = tunnel.RPCResponse{ID: request.ID, Error: "rpc_executor_failed"}
		}
	}()
	result, err := executor.ExecuteRPC(ctx, request)
	if err != nil {
		response.Error = err.Error()
		return response
	}
	response.OK, response.Result = true, result
	return response
}
