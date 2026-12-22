package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Subscription represents an upstream Tsubasa subscription feed.
type Subscription struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	URL             string `json:"url"`
	Enabled         bool   `json:"enabled"`
	IntervalMinutes int    `json:"interval_minutes"`
	LastUpdated     string `json:"last_updated"`
	LastStatus      string `json:"last_status"`
	LastError       string `json:"last_error"`
	NodeCount       int    `json:"node_count"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// SubscriptionHistory records one refresh attempt.
type SubscriptionHistory struct {
	ID             int64  `json:"id"`
	SubscriptionID int64  `json:"subscription_id"`
	Status         string `json:"status"`
	AddedCount     int    `json:"added_count"`
	UpdatedCount   int    `json:"updated_count"`
	RemovedCount   int    `json:"removed_count"`
	TotalCount     int    `json:"total_count"`
	Message        string `json:"message"`
	CreatedAt      string `json:"created_at"`
}

func (d *DB) ListSubscriptions() ([]Subscription, error) {
	rows, err := d.sql.Query(`
		SELECT id, name, url, enabled, interval_minutes, last_updated, last_status, last_error, node_count, created_at, updated_at
		FROM subscriptions ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Subscription, 0)
	for rows.Next() {
		var s Subscription
		var en int
		if err := rows.Scan(&s.ID, &s.Name, &s.URL, &en, &s.IntervalMinutes, &s.LastUpdated, &s.LastStatus, &s.LastError, &s.NodeCount, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.Enabled = en != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) GetSubscription(id int64) (Subscription, error) {
	var s Subscription
	var en int
	err := d.sql.QueryRow(`
		SELECT id, name, url, enabled, interval_minutes, last_updated, last_status, last_error, node_count, created_at, updated_at
		FROM subscriptions WHERE id = ?
	`, id).Scan(&s.ID, &s.Name, &s.URL, &en, &s.IntervalMinutes, &s.LastUpdated, &s.LastStatus, &s.LastError, &s.NodeCount, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	s.Enabled = en != 0
	return s, err
}

func (d *DB) CreateSubscription(s Subscription) (Subscription, error) {
	if s.IntervalMinutes <= 0 {
		s.IntervalMinutes = 360
	}
	now := nowRFC3339()
	res, err := d.sql.Exec(`
		INSERT INTO subscriptions(name, url, enabled, interval_minutes, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)
	`, s.Name, s.URL, boolToInt(s.Enabled), s.IntervalMinutes, now, now)
	if err != nil {
		return s, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return s, err
	}
	return d.GetSubscription(id)
}

func (d *DB) UpdateSubscription(s Subscription) (Subscription, error) {
	if s.IntervalMinutes <= 0 {
		s.IntervalMinutes = 360
	}
	_, err := d.sql.Exec(`
		UPDATE subscriptions SET name=?, url=?, enabled=?, interval_minutes=?, updated_at=? WHERE id=?
	`, s.Name, s.URL, boolToInt(s.Enabled), s.IntervalMinutes, nowRFC3339(), s.ID)
	if err != nil {
		return s, err
	}
	return d.GetSubscription(s.ID)
}

func (d *DB) DeleteSubscription(id int64) error {
	res, err := d.sql.Exec("DELETE FROM subscriptions WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) RecordSubscriptionResult(id int64, status, errMsg string, added, updated, removed, total int, msg string) error {
	now := nowRFC3339()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if status == "ok" {
		if _, err := tx.Exec(`
			UPDATE subscriptions SET last_updated=?, last_status=?, last_error='', node_count=?, updated_at=? WHERE id=?
		`, now, status, total, now, id); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(`
			UPDATE subscriptions SET last_status=?, last_error=?, updated_at=? WHERE id=?
		`, status, errMsg, now, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`
		INSERT INTO subscription_history(subscription_id, status, added_count, updated_count, removed_count, total_count, message, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
	`, id, status, added, updated, removed, total, msg, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) ListSubscriptionHistory(subID int64, limit int) ([]SubscriptionHistory, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.sql.Query(`
		SELECT id, subscription_id, status, added_count, updated_count, removed_count, total_count, message, created_at
		FROM subscription_history WHERE subscription_id = ? ORDER BY id DESC LIMIT ?
	`, subID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SubscriptionHistory, 0)
	for rows.Next() {
		var h SubscriptionHistory
		if err := rows.Scan(&h.ID, &h.SubscriptionID, &h.Status, &h.AddedCount, &h.UpdatedCount, &h.RemovedCount, &h.TotalCount, &h.Message, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// --- Devices ---

// Device represents an authorized LAN client with a Yamabiko yb_ SOCKS key and subscription token.
type Device struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	SocksKey   string `json:"socks_key,omitempty"`
	SubToken   string `json:"sub_token,omitempty"`
	Note       string `json:"note"`
	Enabled    bool   `json:"enabled"`
	LastSeenAt string `json:"last_seen_at"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

func (d *DB) ListDevices() ([]Device, error) {
	rows, err := d.sql.Query(`
		SELECT id, name, socks_key_enc, sub_token_enc, note, enabled, last_seen_at, created_at, updated_at
		FROM devices ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Device, 0)
	for rows.Next() {
		var dev Device
		var keyEnc, tokEnc string
		var en int
		if err := rows.Scan(&dev.ID, &dev.Name, &keyEnc, &tokEnc, &dev.Note, &en, &dev.LastSeenAt, &dev.CreatedAt, &dev.UpdatedAt); err != nil {
			return nil, err
		}
		dev.Enabled = en != 0
		if k, err := d.cipher.Decrypt(keyEnc); err == nil {
			dev.SocksKey = k
		}
		if t, err := d.cipher.Decrypt(tokEnc); err == nil {
			dev.SubToken = t
		}
		out = append(out, dev)
	}
	return out, rows.Err()
}

func (d *DB) GetDevice(id int64) (Device, error) {
	var dev Device
	var keyEnc, tokEnc string
	var en int
	err := d.sql.QueryRow(`
		SELECT id, name, socks_key_enc, sub_token_enc, note, enabled, last_seen_at, created_at, updated_at
		FROM devices WHERE id = ?
	`, id).Scan(&dev.ID, &dev.Name, &keyEnc, &tokEnc, &dev.Note, &en, &dev.LastSeenAt, &dev.CreatedAt, &dev.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return dev, ErrNotFound
	}
	if err != nil {
		return dev, err
	}
	dev.Enabled = en != 0
	if dev.SocksKey, err = d.cipher.Decrypt(keyEnc); err != nil {
		return dev, err
	}
	if dev.SubToken, err = d.cipher.Decrypt(tokEnc); err != nil {
		return dev, err
	}
	return dev, nil
}

func (d *DB) GetDeviceByName(name string) (Device, error) {
	var dev Device
	var keyEnc, tokEnc string
	var en int
	err := d.sql.QueryRow(`
		SELECT id, name, socks_key_enc, sub_token_enc, note, enabled, last_seen_at, created_at, updated_at
		FROM devices WHERE name = ?
	`, name).Scan(&dev.ID, &dev.Name, &keyEnc, &tokEnc, &dev.Note, &en, &dev.LastSeenAt, &dev.CreatedAt, &dev.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return dev, ErrNotFound
	}
	if err != nil {
		return dev, err
	}
	dev.Enabled = en != 0
	if dev.SocksKey, err = d.cipher.Decrypt(keyEnc); err != nil {
		return dev, err
	}
	if dev.SubToken, err = d.cipher.Decrypt(tokEnc); err != nil {
		return dev, err
	}
	return dev, nil
}

func (d *DB) GetDeviceBySubToken(tok string) (Device, error) {
	var dev Device
	if tok == "" {
		return dev, ErrNotFound
	}
	var keyEnc, tokEnc string
	var en int
	err := d.sql.QueryRow(`
		SELECT id, name, socks_key_enc, sub_token_enc, note, enabled, last_seen_at, created_at, updated_at
		FROM devices WHERE sub_token_hash = ?
	`, hashToken(tok)).Scan(&dev.ID, &dev.Name, &keyEnc, &tokEnc, &dev.Note, &en, &dev.LastSeenAt, &dev.CreatedAt, &dev.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return dev, ErrNotFound
	}
	if err != nil {
		return dev, err
	}
	dev.Enabled = en != 0
	if dev.SocksKey, err = d.cipher.Decrypt(keyEnc); err != nil {
		return dev, err
	}
	if dev.SubToken, err = d.cipher.Decrypt(tokEnc); err != nil {
		return dev, err
	}
	return dev, nil
}

func (d *DB) CreateDevice(dev Device) (Device, error) {
	keyEnc, err := d.cipher.Encrypt(dev.SocksKey)
	if err != nil {
		return dev, err
	}
	tokEnc, err := d.cipher.Encrypt(dev.SubToken)
	if err != nil {
		return dev, err
	}
	now := nowRFC3339()
	res, err := d.sql.Exec(`
		INSERT INTO devices(name, socks_key_enc, sub_token_enc, sub_token_hash, note, enabled, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
	`, dev.Name, keyEnc, tokEnc, hashToken(dev.SubToken), dev.Note, boolToInt(dev.Enabled), now, now)
	if err != nil {
		return dev, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return dev, err
	}
	return d.GetDevice(id)
}

func (d *DB) UpdateDevice(dev Device) (Device, error) {
	keyEnc, err := d.cipher.Encrypt(dev.SocksKey)
	if err != nil {
		return dev, err
	}
	tokEnc, err := d.cipher.Encrypt(dev.SubToken)
	if err != nil {
		return dev, err
	}
	_, err = d.sql.Exec(`
		UPDATE devices SET name=?, socks_key_enc=?, sub_token_enc=?, sub_token_hash=?, note=?, enabled=?, updated_at=? WHERE id=?
	`, dev.Name, keyEnc, tokEnc, hashToken(dev.SubToken), dev.Note, boolToInt(dev.Enabled), nowRFC3339(), dev.ID)
	if err != nil {
		return dev, err
	}
	return d.GetDevice(dev.ID)
}

func (d *DB) TouchDeviceSeen(id int64) error {
	_, err := d.sql.Exec("UPDATE devices SET last_seen_at=? WHERE id=?", nowRFC3339(), id)
	return err
}

func (d *DB) DeleteDevice(id int64) error {
	res, err := d.sql.Exec("DELETE FROM devices WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Traffic Samples ---

type TrafficSample struct {
	ID        int64   `json:"id"`
	NodeID    int64   `json:"node_id"`
	TS        int64   `json:"ts"`
	BytesUp   uint64  `json:"bytes_up"`
	BytesDown uint64  `json:"bytes_down"`
	RateUp    float64 `json:"rate_up"`
	RateDown  float64 `json:"rate_down"`
	RTTMs     float64 `json:"rtt_ms"`
	LossPct   float64 `json:"loss_pct"`
	Delivered uint64  `json:"delivered"`
	Recovered uint64  `json:"recovered"`
}

func (d *DB) InsertTrafficSample(s TrafficSample) error {
	_, err := d.sql.Exec(`
		INSERT INTO traffic_samples(node_id, ts, bytes_up, bytes_down, rate_up, rate_down, rtt_ms, loss_pct, delivered, recovered)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, s.NodeID, s.TS, s.BytesUp, s.BytesDown, s.RateUp, s.RateDown, s.RTTMs, s.LossPct, s.Delivered, s.Recovered)
	return err
}

func (d *DB) QueryTrafficSamples(nodeID int64, sinceUnix int64, limit int) ([]TrafficSample, error) {
	if limit <= 0 {
		limit = 360
	}
	rows, err := d.sql.Query(`
		SELECT id, node_id, ts, bytes_up, bytes_down, rate_up, rate_down, rtt_ms, loss_pct, delivered, recovered
		FROM traffic_samples WHERE node_id = ? AND ts >= ? ORDER BY ts ASC LIMIT ?
	`, nodeID, sinceUnix, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TrafficSample, 0)
	for rows.Next() {
		var s TrafficSample
		if err := rows.Scan(&s.ID, &s.NodeID, &s.TS, &s.BytesUp, &s.BytesDown, &s.RateUp, &s.RateDown, &s.RTTMs, &s.LossPct, &s.Delivered, &s.Recovered); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) PruneOldSamples(keepDays int) error {
	cutoff := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour).Unix()
	_, err := d.sql.Exec("DELETE FROM traffic_samples WHERE ts < ?", cutoff)
	return err
}

// --- Events ---

type Event struct {
	ID        int64  `json:"id"`
	Level     string `json:"level"`
	Source    string `json:"source"`
	NodeID    int64  `json:"node_id"`
	Message   string `json:"message"`
	CreatedAt string `json:"created_at"`
}

func (d *DB) AddEvent(level, source string, nodeID int64, message string) (Event, error) {
	now := nowRFC3339()
	res, err := d.sql.Exec(`
		INSERT INTO events(level, source, node_id, message, created_at) VALUES(?, ?, ?, ?, ?)
	`, level, source, nodeID, message, now)
	if err != nil {
		return Event{}, err
	}
	id, _ := res.LastInsertId()
	return Event{ID: id, Level: level, Source: source, NodeID: nodeID, Message: message, CreatedAt: now}, nil
}

func (d *DB) ListEvents(limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.sql.Query("SELECT id, level, source, node_id, message, created_at FROM events ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Event, 0)
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Level, &e.Source, &e.NodeID, &e.Message, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (d *DB) ClearEvents() error {
	_, err := d.sql.Exec("DELETE FROM events")
	return err
}

// --- Engine Versions ---

type EngineVersion struct {
	Version      string `json:"version"`
	Path         string `json:"path"`
	SHA256       string `json:"sha256"`
	WireProtocol int    `json:"wire_protocol"`
	FECKernel    string `json:"fec_kernel"`
	Source       string `json:"source"`
	Active       bool   `json:"active"`
	InstalledAt  string `json:"installed_at"`
}

func (d *DB) ListEngineVersions() ([]EngineVersion, error) {
	rows, err := d.sql.Query(`
		SELECT version, path, sha256, wire_protocol, fec_kernel, source, active, installed_at
		FROM engine_versions ORDER BY installed_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EngineVersion, 0)
	for rows.Next() {
		var v EngineVersion
		var act int
		if err := rows.Scan(&v.Version, &v.Path, &v.SHA256, &v.WireProtocol, &v.FECKernel, &v.Source, &act, &v.InstalledAt); err != nil {
			return nil, err
		}
		v.Active = act != 0
		out = append(out, v)
	}
	return out, rows.Err()
}

func (d *DB) UpsertEngineVersion(v EngineVersion) error {
	now := v.InstalledAt
	if now == "" {
		now = nowRFC3339()
	}
	_, err := d.sql.Exec(`
		INSERT INTO engine_versions(version, path, sha256, wire_protocol, fec_kernel, source, active, installed_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(version) DO UPDATE SET
			path=excluded.path, sha256=excluded.sha256, wire_protocol=excluded.wire_protocol,
			fec_kernel=excluded.fec_kernel, source=excluded.source, installed_at=excluded.installed_at
	`, v.Version, v.Path, v.SHA256, v.WireProtocol, v.FECKernel, v.Source, boolToInt(v.Active), now)
	return err
}

func (d *DB) SetActiveEngineVersion(version string) (EngineVersion, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return EngineVersion{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var v EngineVersion
	var act int
	err = tx.QueryRow(`
		SELECT version, path, sha256, wire_protocol, fec_kernel, source, active, installed_at
		FROM engine_versions WHERE version = ?
	`, version).Scan(&v.Version, &v.Path, &v.SHA256, &v.WireProtocol, &v.FECKernel, &v.Source, &act, &v.InstalledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if _, err := tx.Exec("UPDATE engine_versions SET active = 0"); err != nil {
		return v, err
	}
	if _, err := tx.Exec("UPDATE engine_versions SET active = 1 WHERE version = ?", version); err != nil {
		return v, err
	}
	if err := tx.Commit(); err != nil {
		return v, err
	}
	v.Active = true
	return v, nil
}

func (d *DB) GetActiveEngineVersion() (EngineVersion, error) {
	var v EngineVersion
	var act int
	err := d.sql.QueryRow(`
		SELECT version, path, sha256, wire_protocol, fec_kernel, source, active, installed_at
		FROM engine_versions WHERE active = 1 LIMIT 1
	`).Scan(&v.Version, &v.Path, &v.SHA256, &v.WireProtocol, &v.FECKernel, &v.Source, &act, &v.InstalledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	v.Active = act != 0
	return v, err
}

func (d *DB) DeleteEngineVersion(version string) error {
	var active int
	err := d.sql.QueryRow("SELECT active FROM engine_versions WHERE version = ?", version).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if active != 0 {
		return fmt.Errorf("cannot delete currently active engine version %s", version)
	}
	_, err = d.sql.Exec("DELETE FROM engine_versions WHERE version = ?", version)
	return err
}
