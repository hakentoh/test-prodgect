package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"rf4server/internal/metrics"
	"rf4server/internal/tunnel"
)

// 未启用观测端口时，多个隧道管理器仍共用一份可读写的指标。
var tunnelFallbackReg = prometheus.NewRegistry()

// tunnelRegistryOf 返回隧道指标要注册进的注册表。
func tunnelRegistryOf(obs *metrics.Server) *prometheus.Registry {
	if obs != nil {
		return obs.Registry()
	}
	return tunnelFallbackReg
}

// tunnelMetrics 是隧道指标句柄。
//
// 句柄由 TunnelManager 实例持有，不再用包级变量：包级变量只能靠「构造时给全局
// 变量重新赋值」来初始化，多实例并发构造时与读侧（读循环、send）构成数据竞争，
// 而且后构造的实例会把先构造实例的句柄换掉。
type tunnelMetrics struct {
	up        prometheus.Gauge
	sent      *prometheus.CounterVec
	recv      *prometheus.CounterVec
	dialTotal prometheus.Counter
}

// 注册表是采集器的唯一持有方。重复构造时复用已注册的句柄，不在包级缓存注册表。
func tunnelCollector[T prometheus.Collector](reg *prometheus.Registry, collector T) T {
	if err := reg.Register(collector); err != nil {
		if duplicate, ok := err.(prometheus.AlreadyRegisteredError); ok {
			if existing, ok := duplicate.ExistingCollector.(T); ok {
				return existing
			}
		}
		panic(err)
	}
	return collector
}

func tunnelMetricsFor(reg *prometheus.Registry) tunnelMetrics {
	return tunnelMetrics{
		up:        tunnelCollector(reg, prometheus.NewGauge(prometheus.GaugeOpts{Name: "gateway_tunnel_up", Help: "隧道是否在线（1/0）"})),
		sent:      tunnelCollector(reg, prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gateway_tunnel_sent_total", Help: "隧道发送记录数"}, []string{"type"})),
		recv:      tunnelCollector(reg, prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gateway_tunnel_recv_total", Help: "隧道接收记录数"}, []string{"type"})),
		dialTotal: tunnelCollector(reg, prometheus.NewCounter(prometheus.CounterOpts{Name: "gateway_tunnel_dials_total", Help: "隧道拨号次数"})),
	}
}

// TunnelManager 网关侧隧道客户端：维持到 gameserver 的连接，收发会话记录。
//
// 隧道断开策略：杀掉全部会话的客户端连接（客户端会自动重连并经 handoff 恢复），
// 然后带退避重拨。这是最保守且协议安全的做法——主服侧会话随隧道丢失而丢失，
// 但 RC4/计数器 handoff 保证客户端无感续玩。
type TunnelManager struct {
	addr string
	psk  string
	log  *slog.Logger
	gw   *RealtimeServer

	mu         sync.Mutex
	conn       *tunnel.Conn
	retryN     int
	closed     bool
	dialing    chan struct{} // 本轮拨号结束时关闭，等待者各自响应调用方的取消。
	cancelDial context.CancelFunc
	onState    func(up bool)
	// gen 是连接代际号：每成功拨号一次 +1，读循环带着自己的代际跑。
	// 收尾时比较代际，就能区分「我退出了，通道也没了」与「我退出了，
	// 但别人已经换上新连接」。只看 m.conn 指针不够：写失败时可能把
	// m.conn 清成 nil，此时读循环看到 nil 既可能是「没有新连接」，
	// 也可能是「新连接刚被别处换走」，两种情形处理方式相反。
	gen       uint64
	eventMu   sync.RWMutex
	eventSink func(tunnel.ServerEvent)
	rpc       tunnelRPCClient

	// tl 是本实例持有的隧道指标句柄：构造时确定，之后只由本实例的拨号路径、
	// 读循环与 send 访问。同一观测注册表下多个实例共用同一份句柄，句柄本身
	// 并发安全；实例之间不再互相覆盖。
	tl tunnelMetrics
}

// errTunnelClosed 表示隧道管理器已关闭，不再拨号。
var errTunnelClosed = errors.New("隧道已关闭")

// NewTunnelManager 构建隧道管理器（不拨号；首次 sendOpen 时懒拨）。
func NewTunnelManager(addr, psk string, log *slog.Logger, obs *metrics.Server, onState func(up bool)) *TunnelManager {
	tl := tunnelMetricsFor(tunnelRegistryOf(obs))
	return &TunnelManager{
		addr: addr, psk: psk, log: log, onState: onState, tl: tl,
		rpc: newTunnelRPCClient(),
	}
}

// SetServerEventSink installs an optional sink for server-originated events.
func (m *TunnelManager) SetServerEventSink(sink func(tunnel.ServerEvent)) {
	m.eventMu.Lock()
	m.eventSink = sink
	m.eventMu.Unlock()
}

func (m *TunnelManager) dispatchServerEvent(payload []byte) {
	var event tunnel.ServerEvent
	if err := json.Unmarshal(payload, &event); err != nil || event.UserID <= 0 || event.Event == "" {
		return
	}
	m.eventMu.RLock()
	sink := m.eventSink
	m.eventMu.RUnlock()
	if sink == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			m.log.Error("server event sink panic", "err", r)
		}
	}()
	sink(event)
}

// SetGateway 绑定 realtime 服务（收下行记录时派发）。
func (m *TunnelManager) SetGateway(gw *RealtimeServer) { m.gw = gw }

// getConn 取当前隧道连接；不在则拨号（含退避）。
func (m *TunnelManager) getConn() (*tunnel.Conn, error) {
	return m.getConnContext(context.Background())
}

// 同时只允许一次拨号。排队请求取消不影响拨号者，拨号者取消时由下一位接手。
func (m *TunnelManager) getConnContext(ctx context.Context) (*tunnel.Conn, error) {
	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, errTunnelClosed
		}
		if err := ctx.Err(); err != nil {
			m.mu.Unlock()
			return nil, err
		}
		if c := m.conn; c != nil {
			select {
			case <-c.Done():
				m.conn = nil
			default:
				m.mu.Unlock()
				return c, nil
			}
		}
		if done := m.dialing; done != nil {
			m.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-done:
				continue
			}
		}

		dialCtx, cancel := context.WithCancel(ctx)
		m.dialing = make(chan struct{})
		m.cancelDial = cancel
		retry := m.retryN
		m.mu.Unlock()

		c, err := m.dial(dialCtx, retry)
		cancel()

		m.mu.Lock()
		close(m.dialing)
		m.dialing, m.cancelDial = nil, nil
		if m.closed || ctx.Err() != nil {
			closed := m.closed
			m.mu.Unlock()
			if c != nil {
				_ = c.Close()
			}
			if closed {
				return nil, errTunnelClosed
			}
			return nil, ctx.Err()
		}
		if err != nil {
			m.retryN++
			m.mu.Unlock()
			return nil, err
		}
		m.retryN = 0
		m.conn = c
		m.gen++
		gen := m.gen
		m.tl.up.Set(1)
		m.tl.dialTotal.Inc()
		state := m.onState
		m.mu.Unlock()

		m.log.Info("隧道已连接", "addr", m.addr, "remote", c.RemoteAddr())
		// 先报告在线再启动读循环，避免立即断开时离线回调被反向覆盖。
		if state != nil {
			state(true)
		}
		go m.readLoop(c, gen)
		return c, nil
	}
}

func (m *TunnelManager) dial(ctx context.Context, retry int) (*tunnel.Conn, error) {
	if retry > 0 {
		backoff := time.Duration(1<<min(retry, 5)) * time.Second
		m.log.Info("隧道重连退避", "wait", backoff)
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return tunnel.DialContext(ctx, m.addr, m.psk)
}

// readLoop 读隧道下行记录并派发到会话。
//
// gen 是本次连接建立时分配的代际号，收尾时用它判断自己是不是「还在岗」。
func (m *TunnelManager) readLoop(c *tunnel.Conn, gen uint64) {
	defer func() {
		// 收尾要分清两种情况：
		//   1. 退出的就是当前连接（代际仍等于自己）——隧道真的断了，
		//      清在线指标、报离线、踢掉全部会话让客户端重连；
		//   2. 别人已经换上新连接（代际变大了）——旧连接只关自己，
		//      不能碰任何全局状态，否则会把新隧道上的健康会话一起杀掉。
		//
		// 判据用代际而不是 m.conn == c：写失败时可能把 m.conn 清成
		// nil，读循环随后看到 nil。若把「指针不等」当成已被接替，
		// nil 这两种含义（没有新连接 / 新连接刚被换走）就被混在一处，
		// 结果是离线回调与 dropAll 都被跳过，主服已没有对应隧道会话、
		// 网关侧会话却还挂着，后续请求全部静默丢失。
		m.mu.Lock()
		superseded := m.gen != gen
		if !superseded {
			m.conn = nil
			m.retryN++
		}
		m.mu.Unlock()
		_ = c.Close()
		if superseded {
			return
		}
		m.tl.up.Set(0)
		if m.onState != nil {
			m.onState(false)
		}
		m.log.Warn("隧道断开：杀掉全部在线会话（客户端将自动重连并恢复）")
		if m.gw != nil {
			m.gw.dropAll("tunnel_down")
		}
	}()
	for {
		rt, sid, payload, err := c.ReadRecord()
		if err != nil {
			return
		}
		m.tl.recv.WithLabelValues(rt.String()).Inc()
		switch rt {
		case tunnel.TypeData:
			if m.gw == nil {
				continue
			}
			if s := m.gw.byID(sid); s != nil {
				s.EnqueueData(payload)
			}
		case tunnel.TypeClose:
			if m.gw != nil {
				if s := m.gw.byID(sid); s != nil {
					s.Close(string(payload))
				}
			}
		case tunnel.TypePing:
			_ = c.WriteRecord(tunnel.TypePong, 0, nil)
		case tunnel.TypeRPCResponse:
			var response tunnel.RPCResponse
			if json.Unmarshal(payload, &response) == nil {
				if ch := m.rpc.take(rpcKey{c, response.ID}, sid); ch != nil {
					ch <- response
				}
			}
		case tunnel.TypeServerEvent:
			m.dispatchServerEvent(payload)
		case tunnel.TypeOpen, tunnel.TypePong, tunnel.TypeRPCRequest:
			// 网关不收 OPEN；PONG 忽略
		}
	}
}

// sendOpen 发送 OPEN。
func (m *TunnelManager) sendOpen(sid uint64, op tunnel.OpenPayload) error {
	b, err := json.Marshal(op)
	if err != nil {
		return err
	}
	return m.send(tunnel.TypeOpen, sid, b)
}

// sendData 转发客户端明文信封。
func (m *TunnelManager) sendData(sid uint64, payload []byte) error {
	return m.send(tunnel.TypeData, sid, payload)
}

// sendClose 通知主服会话结束。
func (m *TunnelManager) sendClose(sid uint64, reason string) error {
	return m.send(tunnel.TypeClose, sid, []byte(reason))
}

func (m *TunnelManager) send(rt tunnel.RecordType, sid uint64, payload []byte) error {
	c, err := m.getConn()
	if err != nil {
		return err
	}
	return m.writeRecord(context.Background(), c, rt, sid, payload)
}

// 写入和响应等待必须绑定同一条连接。写失败时不能在这里隐式重拨并重发。
func (m *TunnelManager) writeRecord(ctx context.Context, c *tunnel.Conn, rt tunnel.RecordType, sid uint64, payload []byte) error {
	if err := c.WriteRecordContext(ctx, rt, sid, payload); err != nil {
		select {
		case <-c.Done():
			m.mu.Lock()
			if m.conn == c {
				m.conn = nil
			}
			m.mu.Unlock()
		default:
		}
		if ctx.Err() == nil {
			m.log.Warn("隧道发送失败", "type", rt, "err", err)
		}
		return err
	}
	m.tl.sent.WithLabelValues(rt.String()).Inc()
	return nil
}

// Close 关闭当前隧道并阻止后续拨号。
func (m *TunnelManager) Close() {
	m.mu.Lock()
	m.closed = true
	cancel := m.cancelDial
	c := m.conn
	m.conn = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if c != nil {
		_ = c.Close()
	}
	m.rpc.writes.Wait()
}
