package process

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	maxRingLines = 500
	maxLogBytes  = 5 << 20
)

// LogEntry represents one redacted log line.
type LogEntry struct {
	Timestamp string `json:"timestamp"`
	Source    string `json:"source"`
	NodeID    int64  `json:"node_id"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

// LogStore maintains per-node and global ring buffers plus rotating log files.
type LogStore struct {
	dir       string
	mu        sync.RWMutex
	global    []LogEntry
	perNode   map[int64][]LogEntry
	onPublish func(LogEntry)
}

// NewLogStore creates a log store rooted at dir.
func NewLogStore(dir string) *LogStore {
	_ = os.MkdirAll(dir, 0o700)
	return &LogStore{
		dir:     dir,
		global:  make([]LogEntry, 0, maxRingLines),
		perNode: make(map[int64][]LogEntry),
	}
}

// SetPublisher registers a real-time callback (e.g., SSE broadcaster).
func (l *LogStore) SetPublisher(fn func(LogEntry)) {
	l.mu.Lock()
	l.onPublish = fn
	l.mu.Unlock()
}

// Append adds a redacted entry to memory rings and the rotating log file.
func (l *LogStore) Append(nodeID int64, source, level, message string) LogEntry {
	entry := LogEntry{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Source:    source,
		NodeID:    nodeID,
		Level:     level,
		Message:   message,
	}
	l.mu.Lock()
	l.global = appendRing(l.global, entry)
	if nodeID > 0 {
		l.perNode[nodeID] = appendRing(l.perNode[nodeID], entry)
	}
	pub := l.onPublish
	l.mu.Unlock()

	l.writeFile(nodeID, entry)
	if pub != nil {
		pub(entry)
	}
	return entry
}

func appendRing(buf []LogEntry, entry LogEntry) []LogEntry {
	if len(buf) >= maxRingLines {
		copy(buf, buf[1:])
		buf[len(buf)-1] = entry
		return buf
	}
	return append(buf, entry)
}

func (l *LogStore) filePath(nodeID int64) string {
	if nodeID > 0 {
		return filepath.Join(l.dir, fmt.Sprintf("node-%d.log", nodeID))
	}
	return filepath.Join(l.dir, "manager.log")
}

func (l *LogStore) writeFile(nodeID int64, e LogEntry) {
	path := l.filePath(nodeID)
	if fi, err := os.Stat(path); err == nil && fi.Size() >= maxLogBytes {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "%s [%s] [%s] %s\n", e.Timestamp, e.Level, e.Source, e.Message)
}

// Query returns recent log entries (nodeID == 0 returns global).
func (l *LogStore) Query(nodeID int64, limit int) []LogEntry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	src := l.global
	if nodeID > 0 {
		src = l.perNode[nodeID]
	}
	if len(src) == 0 {
		return []LogEntry{}
	}
	if limit <= 0 || limit > len(src) {
		limit = len(src)
	}
	out := make([]LogEntry, limit)
	copy(out, src[len(src)-limit:])
	return out
}

// Clear empties memory buffers and removes log files.
func (l *LogStore) Clear(nodeID int64) {
	l.mu.Lock()
	if nodeID > 0 {
		delete(l.perNode, nodeID)
	} else {
		l.global = make([]LogEntry, 0, maxRingLines)
		l.perNode = make(map[int64][]LogEntry)
	}
	l.mu.Unlock()
	if nodeID > 0 {
		_ = os.Remove(l.filePath(nodeID))
		return
	}
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			_ = os.Remove(filepath.Join(l.dir, ent.Name()))
		}
	}
}

// ReadRawFile returns the contents of the log file for download.
func (l *LogStore) ReadRawFile(nodeID int64) ([]byte, error) {
	data, err := os.ReadFile(l.filePath(nodeID))
	if os.IsNotExist(err) {
		return []byte{}, nil
	}
	return data, err
}
