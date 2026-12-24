package gateway

import (
	"context"
	"encoding/json"
	"sync"

	"rf4server/internal/tunnel"
)

// RPC 响应按连接、业务请求编号和本次发送编号匹配。写入任务由 TunnelManager
// 在关闭当前连接之后回收，等待响应的调用共用连接关闭通知。
type tunnelRPCClient struct {
	mu     sync.Mutex
	seq    uint64
	calls  map[rpcKey]map[uint64]chan tunnel.RPCResponse
	slot   chan struct{}
	writes sync.WaitGroup
}

func newTunnelRPCClient() tunnelRPCClient {
	return tunnelRPCClient{
		slot:  make(chan struct{}, 1),
		calls: make(map[rpcKey]map[uint64]chan tunnel.RPCResponse),
	}
}

// 旧版主服可能回传零编号。仅允许同一连接上的唯一等待者接收此类响应。
type rpcKey struct {
	conn *tunnel.Conn
	id   string
}

func (r *tunnelRPCClient) register(key rpcKey) (uint64, <-chan tunnel.RPCResponse) {
	ch := make(chan tunnel.RPCResponse, 1)
	r.mu.Lock()
	r.seq++
	attempt := r.seq
	calls := r.calls[key]
	if calls == nil {
		calls = make(map[uint64]chan tunnel.RPCResponse)
		r.calls[key] = calls
	}
	calls[attempt] = ch
	r.mu.Unlock()
	return attempt, ch
}

func (r *tunnelRPCClient) take(key rpcKey, attempt uint64) chan tunnel.RPCResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := r.calls[key]
	if attempt == 0 && len(calls) == 1 {
		for only := range calls {
			attempt = only
		}
	}
	ch := calls[attempt]
	delete(calls, attempt)
	if len(calls) == 0 {
		delete(r.calls, key)
	}
	return ch
}

// RequestRPC sends an optional extension request over the existing tunnel.
func (m *TunnelManager) RequestRPC(ctx context.Context, request tunnel.RPCRequest) (tunnel.RPCResponse, error) {
	payload, err := json.Marshal(request)
	if err != nil {
		return tunnel.RPCResponse{}, err
	}
	conn, err := m.getConnContext(ctx)
	if err != nil {
		return tunnel.RPCResponse{}, err
	}
	key := rpcKey{conn, request.ID}
	attempt, ch := m.rpc.register(key)
	defer m.rpc.take(key, attempt)
	if err := m.writeRPC(ctx, conn, attempt, payload); err != nil {
		return tunnel.RPCResponse{}, err
	}
	select {
	case response := <-ch:
		return response, nil
	case <-conn.Done():
		return tunnel.RPCResponse{}, tunnel.ErrClosed
	case <-ctx.Done():
		return tunnel.RPCResponse{}, ctx.Err()
	}
}

// 调用方可以随时离开，但已开始写入的记录必须完整发送。至多一个 RPC 写任务
// 占用共享连接，其他调用直接在调用方等待，可随时取消。payload 由 RequestRPC 独占。
func (m *TunnelManager) writeRPC(ctx context.Context, conn *tunnel.Conn, attempt uint64, payload []byte) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-conn.Done():
		return tunnel.ErrClosed
	case m.rpc.slot <- struct{}{}:
	}
	m.mu.Lock()
	if m.closed || m.conn != conn {
		m.mu.Unlock()
		<-m.rpc.slot
		return tunnel.ErrClosed
	}
	written := make(chan error, 1)
	m.rpc.writes.Go(func() {
		defer func() { <-m.rpc.slot }()
		written <- m.writeRecord(ctx, conn, tunnel.TypeRPCRequest, attempt, payload)
	})
	m.mu.Unlock()
	select {
	case err := <-written:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-conn.Done():
		return tunnel.ErrClosed
	}
}
