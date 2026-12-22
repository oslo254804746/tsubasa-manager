package api

import (
	"encoding/json"
	"sync"
)

// SSEEvent represents a server-sent event payload.
type SSEEvent struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// Hub broadcasts real-time updates (overview, node state, logs) to connected SSE clients.
type Hub struct {
	mu      sync.RWMutex
	clients map[chan []byte]struct{}
}

// NewHub creates an SSE broadcast hub.
func NewHub() *Hub {
	return &Hub{clients: make(map[chan []byte]struct{})}
}

// Subscribe registers a client channel.
func (h *Hub) Subscribe() chan []byte {
	ch := make(chan []byte, 32)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

// Unsubscribe removes a client channel.
func (h *Hub) Unsubscribe(ch chan []byte) {
	h.mu.Lock()
	if _, ok := h.clients[ch]; ok {
		delete(h.clients, ch)
		close(ch)
	}
	h.mu.Unlock()
}

// Broadcast serializes and sends an event to all subscribers without blocking.
func (h *Hub) Broadcast(evType string, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		return
	}
	msg := append([]byte("event: "+evType+"\ndata: "), b...)
	msg = append(msg, '\n', '\n')
	h.mu.RLock()
	for ch := range h.clients {
		select {
		case ch <- msg:
		default:
		}
	}
	h.mu.RUnlock()
}
