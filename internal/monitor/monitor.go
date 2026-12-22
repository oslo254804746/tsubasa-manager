package monitor

import (
	"context"
	"sync"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/engine"
	"github.com/oslo254804746/tsubasa-manager/internal/process"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

// NodeTelemetry holds honest live telemetry sourced directly from Yamabiko's /status.
type NodeTelemetry struct {
	NodeID           int64                 `json:"node_id"`
	UpdatedAt        string                `json:"updated_at"`
	RateUp           float64               `json:"rate_up"`             // bytes/s (application payload)
	RateDown         float64               `json:"rate_down"`           // bytes/s (application payload)
	BytesUp          uint64                `json:"bytes_up"`            // cumulative payload bytes
	BytesDown        uint64                `json:"bytes_down"`          // cumulative payload bytes
	RTTMs            float64               `json:"rtt_ms"`
	MinRTTMs         float64               `json:"min_rtt_ms"`
	BtlBwMbps        float64               `json:"btlbw_mbps"`
	RawLossPct       float64               `json:"raw_loss_pct"`        // measured inbound wire loss estimate (%)
	ResidualLossNote string                `json:"residual_loss_note"`  // honest note: upstream v310.29 exposes target, not counter
	FECTarget        float64               `json:"fec_target"`          // configured target residual loss budget
	Delivered        uint64                `json:"delivered"`
	Recovered        uint64                `json:"recovered"`
	FECRecoveryRatio float64               `json:"fec_recovery_ratio"`  // recovered / delivered (computed from real counters)
	WindowLo         int                   `json:"window_lo"`
	WindowHi         int                   `json:"window_hi"`
	MaxWire          int                   `json:"max_wire"`
	Secured          bool                  `json:"secured"`
	PathCount        int                   `json:"path_count"`
	Paths            []engine.PathSnapshot `json:"paths,omitempty"`
	Hops             []engine.HopSnapshot  `json:"hops,omitempty"`
}

// OverviewSnapshot powers the Overview dashboard and SSE broadcasts.
type OverviewSnapshot struct {
	Timestamp     int64                    `json:"ts"`
	TotalNodes    int                      `json:"total_nodes"`
	OnlineNodes   int                      `json:"online_nodes"`
	SleepingNodes int                      `json:"sleeping_nodes"`
	ErrorNodes    int                      `json:"error_nodes"`
	RateUp        float64                  `json:"rate_up"`
	RateDown      float64                  `json:"rate_down"`
	TodayUp       uint64                   `json:"today_up"`
	TodayDown     uint64                   `json:"today_down"`
	MemoryBytes   uint64                   `json:"memory_bytes"`
	TotalDeliv    uint64                   `json:"total_delivered"`
	TotalRecov    uint64                   `json:"total_recovered"`
	AvgRTTMs      float64                  `json:"avg_rtt_ms"`
	AvgLossPct    float64                  `json:"avg_loss_pct"`
	Nodes         map[int64]NodeTelemetry  `json:"nodes"`
}

type prevCounter struct {
	bytesUp   uint64
	bytesDown uint64
	at        time.Time
}

// Monitor polls running Yamabiko instances, tracks deltas, persists downsampled history, and broadcasts updates.
type Monitor struct {
	db     *storage.DB
	proc   *process.Manager
	onTick func(OverviewSnapshot)

	mu        sync.RWMutex
	telemetry map[int64]NodeTelemetry
	prev      map[int64]prevCounter
	lastSave  time.Time
	lastPrune time.Time

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New creates a telemetry monitor.
func New(db *storage.DB, proc *process.Manager) *Monitor {
	ctx, cancel := context.WithCancel(context.Background())
	return &Monitor{
		db:        db,
		proc:      proc,
		telemetry: make(map[int64]NodeTelemetry),
		prev:      make(map[int64]prevCounter),
		ctx:       ctx,
		cancel:    cancel,
	}
}

// SetCallback registers the broadcast callback invoked after each poll cycle.
func (m *Monitor) SetCallback(fn func(OverviewSnapshot)) {
	m.mu.Lock()
	m.onTick = fn
	m.mu.Unlock()
}

// Start begins background polling every 2 seconds.
func (m *Monitor) Start() {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.poll()
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-tick.C:
				m.poll()
			}
		}
	}()
}

// Stop halts background polling.
func (m *Monitor) Stop() {
	m.cancel()
	m.wg.Wait()
}

func (m *Monitor) poll() {
	nodes, err := m.db.ListNodes()
	if err != nil {
		return
	}
	runtimes := m.proc.AllRuntimes()
	now := time.Now()
	nowStr := now.UTC().Format(time.RFC3339)

	var totalUpRate, totalDownRate, rttSum, lossSum float64
	var totalDeliv, totalRecov uint64
	var online, sleeping, errored, rttCount int

	m.mu.Lock()
	saveHistory := now.Sub(m.lastSave) >= 10*time.Second
	if saveHistory {
		m.lastSave = now
	}
	shouldPrune := now.Sub(m.lastPrune) >= 6*time.Hour
	if shouldPrune {
		m.lastPrune = now
	}
	m.mu.Unlock()

	for _, n := range nodes {
		rt := runtimes[n.ID]
		switch rt.State {
		case process.StateRunning:
			online++
		case process.StateSleeping:
			sleeping++
		case process.StateError:
			errored++
		}
		if rt.State != process.StateRunning {
			continue
		}

		pctx, cancel := context.WithTimeout(m.ctx, 2*time.Second)
		st, err := m.proc.Status(pctx, n.ID)
		cancel()
		if err != nil || st == nil {
			continue
		}

		var rateUp, rateDown float64
		var deltaUp, deltaDown uint64
		m.mu.Lock()
		if prev, ok := m.prev[n.ID]; ok {
			dt := now.Sub(prev.at).Seconds()
			if dt > 0 {
				if st.Stats.BytesUp >= prev.bytesUp {
					deltaUp = st.Stats.BytesUp - prev.bytesUp
					rateUp = float64(deltaUp) / dt
				}
				if st.Stats.BytesDown >= prev.bytesDown {
					deltaDown = st.Stats.BytesDown - prev.bytesDown
					rateDown = float64(deltaDown) / dt
				}
			}
		}
		m.prev[n.ID] = prevCounter{bytesUp: st.Stats.BytesUp, bytesDown: st.Stats.BytesDown, at: now}
		m.mu.Unlock()

		if deltaUp > 0 || deltaDown > 0 {
			_ = m.db.AddNodeTraffic(n.ID, deltaUp, deltaDown)
		}

		ratio := 0.0
		if st.Stats.Delivered > 0 {
			ratio = float64(st.Stats.Recovered) / float64(st.Stats.Delivered)
		}
		pathCount := 1
		if len(st.Paths) > 0 {
			pathCount = len(st.Paths)
		}
		tel := NodeTelemetry{
			NodeID:           n.ID,
			UpdatedAt:        nowStr,
			RateUp:           rateUp,
			RateDown:         rateDown,
			BytesUp:          st.Stats.BytesUp,
			BytesDown:        st.Stats.BytesDown,
			RTTMs:            st.Stats.RTTMs,
			MinRTTMs:         st.Stats.MinRTTMs,
			BtlBwMbps:        st.Stats.BtlBwMbps,
			RawLossPct:       st.Stats.LossPct,
			ResidualLossNote: "上游 v310.29 未暴露残余丢包计数器，仅显示配置的 fec.target 目标值",
			FECTarget:        n.FECTarget,
			Delivered:        st.Stats.Delivered,
			Recovered:        st.Stats.Recovered,
			FECRecoveryRatio: ratio,
			WindowLo:         st.Stats.WindowLo,
			WindowHi:         st.Stats.WindowHi,
			MaxWire:          st.Stats.MaxWire,
			Secured:          st.Stats.Secured,
			PathCount:        pathCount,
			Paths:            st.Paths,
			Hops:             st.Stats.Hops,
		}
		m.mu.Lock()
		m.telemetry[n.ID] = tel
		m.mu.Unlock()

		totalUpRate += rateUp
		totalDownRate += rateDown
		totalDeliv += st.Stats.Delivered
		totalRecov += st.Stats.Recovered
		if st.Stats.RTTMs > 0 {
			rttSum += st.Stats.RTTMs
			lossSum += st.Stats.LossPct
			rttCount++
		}
		if saveHistory {
			_ = m.db.InsertTrafficSample(storage.TrafficSample{
				NodeID:    n.ID,
				TS:        now.Unix(),
				BytesUp:   st.Stats.BytesUp,
				BytesDown: st.Stats.BytesDown,
				RateUp:    rateUp,
				RateDown:  rateDown,
				RTTMs:     st.Stats.RTTMs,
				LossPct:   st.Stats.LossPct,
				Delivered: st.Stats.Delivered,
				Recovered: st.Stats.Recovered,
			})
		}
	}

	avgRTT, avgLoss := 0.0, 0.0
	if rttCount > 0 {
		avgRTT = rttSum / float64(rttCount)
		avgLoss = lossSum / float64(rttCount)
	}
	if saveHistory {
		_ = m.db.InsertTrafficSample(storage.TrafficSample{
			NodeID:    0,
			TS:        now.Unix(),
			RateUp:    totalUpRate,
			RateDown:  totalDownRate,
			RTTMs:     avgRTT,
			LossPct:   avgLoss,
			Delivered: totalDeliv,
			Recovered: totalRecov,
		})
	}
	if shouldPrune {
		_ = m.db.PruneOldSamples(7)
		_ = m.db.PruneExpiredSessions()
	}

	snap := m.BuildSnapshot(len(nodes), online, sleeping, errored, totalUpRate, totalDownRate, totalDeliv, totalRecov, avgRTT, avgLoss)
	m.mu.RLock()
	fn := m.onTick
	m.mu.RUnlock()
	if fn != nil {
		fn(snap)
	}
}

// Snapshot returns the latest computed OverviewSnapshot.
func (m *Monitor) Snapshot() OverviewSnapshot {
	nodes, _ := m.db.ListNodes()
	runtimes := m.proc.AllRuntimes()
	var online, sleeping, errored, rttCount int
	var upRate, downRate, rttSum, lossSum float64
	var deliv, recov uint64
	m.mu.RLock()
	for _, n := range nodes {
		rt := runtimes[n.ID]
		switch rt.State {
		case process.StateRunning:
			online++
			if t, ok := m.telemetry[n.ID]; ok {
				upRate += t.RateUp
				downRate += t.RateDown
				deliv += t.Delivered
				recov += t.Recovered
				if t.RTTMs > 0 {
					rttSum += t.RTTMs
					lossSum += t.RawLossPct
					rttCount++
				}
			}
		case process.StateSleeping:
			sleeping++
		case process.StateError:
			errored++
		}
	}
	m.mu.RUnlock()
	avgRTT, avgLoss := 0.0, 0.0
	if rttCount > 0 {
		avgRTT = rttSum / float64(rttCount)
		avgLoss = lossSum / float64(rttCount)
	}
	return m.BuildSnapshot(len(nodes), online, sleeping, errored, upRate, downRate, deliv, recov, avgRTT, avgLoss)
}

func (m *Monitor) BuildSnapshot(total, online, sleeping, errored int, upRate, downRate float64, deliv, recov uint64, avgRTT, avgLoss float64) OverviewSnapshot {
	todayUp, todayDown, _ := m.db.TodayTrafficTotal()
	m.mu.RLock()
	cp := make(map[int64]NodeTelemetry, len(m.telemetry))
	for k, v := range m.telemetry {
		cp[k] = v
	}
	m.mu.RUnlock()
	return OverviewSnapshot{
		Timestamp:     time.Now().Unix(),
		TotalNodes:    total,
		OnlineNodes:   online,
		SleepingNodes: sleeping,
		ErrorNodes:    errored,
		RateUp:        upRate,
		RateDown:      downRate,
		TodayUp:       todayUp,
		TodayDown:     todayDown,
		MemoryBytes:   m.proc.TotalRSSBytes(),
		TotalDeliv:    deliv,
		TotalRecov:    recov,
		AvgRTTMs:      avgRTT,
		AvgLossPct:    avgLoss,
		Nodes:         cp,
	}
}

// NodeStats returns telemetry for a single node.
func (m *Monitor) NodeStats(nodeID int64) (NodeTelemetry, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.telemetry[nodeID]
	return t, ok
}
