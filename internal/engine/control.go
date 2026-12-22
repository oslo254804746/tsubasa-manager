package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// ControlStatus matches Yamabiko v310.29 GET /status response schema.
type ControlStatus struct {
	Active  string         `json:"active"`
	Version string         `json:"version"`
	Exits   []string       `json:"exits"`
	Stats   StatsSnapshot  `json:"stats"`
	Paths   []PathSnapshot `json:"paths,omitempty"`
}

// StatsSnapshot matches Tsubasa v310.29 metrics.Snapshot JSON.
// Note: loss_pct is the rolling raw inbound wire loss estimate from the FEC decoder.
// bytes_up/bytes_down are application payload bytes (not redundant wire bytes).
type StatsSnapshot struct {
	RTTMs     float64       `json:"rtt_ms"`
	MinRTTMs  float64       `json:"min_rtt_ms"`
	BtlBwMbps float64       `json:"btlbw_mbps"`
	LossPct   float64       `json:"loss_pct"`
	WindowLo  int           `json:"window_lo"`
	WindowHi  int           `json:"window_hi"`
	MaxWire   int           `json:"max_wire"`
	Delivered uint64        `json:"delivered"`
	Recovered uint64        `json:"recovered"`
	BytesUp   uint64        `json:"bytes_up"`
	BytesDown uint64        `json:"bytes_down"`
	Secured   bool          `json:"secured"`
	Hops      []HopSnapshot `json:"hops,omitempty"`
}

// HopSnapshot matches Tsubasa per-hop metrics.
type HopSnapshot struct {
	Hop       int     `json:"hop"`
	MinRTTMs  float64 `json:"min_rtt_ms"`
	LossPct   float64 `json:"loss_pct"`
	BtlBwMbps float64 `json:"btlbw_mbps"`
	WinLo     int     `json:"window_lo"`
	WinHi     int     `json:"window_hi"`
}

// PathSnapshot matches Yamabiko pathsJSON entry (present when paths > 1).
type PathSnapshot struct {
	ID     uint8    `json:"id"`
	Active bool     `json:"active"`
	Dead   bool     `json:"dead"`
	RTTMs  int64    `json:"rtt_ms"`
	Loss   *float64 `json:"loss,omitempty"`
	Sent   uint64   `json:"sent"`
	Recv   uint64   `json:"received"`
}

// ControlClient talks to a running Yamabiko instance over unix: IPC or loopback TCP.
// CRITICAL: Yamabiko's localGuard validates Host is loopback even on unix sockets,
// so requests always target http://127.0.0.1/<path> regardless of underlying transport.
type ControlClient struct {
	addr    string
	baseURL string
	client  *http.Client
}

// NewControlClient builds an IPC/HTTP client for controlAddr ("unix:/abs/path" or "127.0.0.1:port").
func NewControlClient(controlAddr string) *ControlClient {
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	tr := &http.Transport{
		DisableKeepAlives: true,
	}
	baseURL := "http://" + strings.TrimSpace(controlAddr)
	if sockPath, ok := strings.CutPrefix(strings.TrimSpace(controlAddr), "unix:"); ok {
		baseURL = "http://127.0.0.1"
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", sockPath)
		}
	} else {
		tr.DialContext = dialer.DialContext
	}
	return &ControlClient{
		addr:    controlAddr,
		baseURL: baseURL,
		client: &http.Client{
			Transport: tr,
			Timeout:   3 * time.Second,
		},
	}
}

// Healthz checks GET /healthz.
func (c *ControlClient) Healthz(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz HTTP %d", resp.StatusCode)
	}
	return nil
}

// Status fetches GET /status.
func (c *ControlClient) Status(ctx context.Context) (*ControlStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/status", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("status HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var st ControlStatus
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&st); err != nil {
		return nil, err
	}
	return &st, nil
}

// Metrics fetches raw Prometheus text from GET /metrics.
func (c *ControlClient) Metrics(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/metrics", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("metrics HTTP %d", resp.StatusCode)
	}
	return string(b), nil
}

// Quit asks Yamabiko to shut down gracefully via POST /quit.
func (c *ControlClient) Quit(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/quit", nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("quit HTTP %d", resp.StatusCode)
	}
	return nil
}
