package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("record not found")

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// --- Settings ---

func (d *DB) GetSetting(key string) (string, bool, error) {
	var val string
	err := d.sql.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (d *DB) SetSetting(key, val string) error {
	_, err := d.sql.Exec(`
		INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, val)
	return err
}

func (d *DB) LoadSettings() (config.Settings, error) {
	s := config.DefaultSettings()
	raw, ok, err := d.GetSetting("manager_settings")
	if err != nil {
		return s, err
	}
	if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			return s, fmt.Errorf("parse manager_settings: %w", err)
		}
		var rawMap map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &rawMap); err == nil {
			if _, hasMode := rawMap["exposure_mode"]; !hasMode {
				s.ExposureMode = ""
			}
		}
	}
	s.APISecret = ""
	s.Normalize()
	if hash, ok, err := d.GetSetting("admin_password_hash"); err == nil && ok {
		s.AdminPasswordHash = hash
	}
	secret, err := d.LoadAPISecret()
	if err != nil {
		return s, err
	}
	s.APISecret = secret
	if encTok, ok, err := d.GetSetting("global_sub_token_enc"); err == nil && ok && encTok != "" {
		if dec, derr := d.cipher.Decrypt(encTok); derr == nil {
			s.GlobalSubToken = dec
		}
	}
	if s.GlobalSubToken == "" {
		tok, rerr := config.RandomHex(24)
		if rerr != nil {
			return s, rerr
		}
		s.GlobalSubToken = tok
		if err := d.SaveGlobalSubToken(tok); err != nil {
			return s, err
		}
	}
	return s, nil
}

func (d *DB) SaveSettings(s config.Settings) error {
	s.Normalize()
	apiSecret := s.APISecret
	cp := s
	cp.AdminPasswordHash = ""
	cp.GlobalSubToken = ""
	cp.APISecret = ""
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	if err := d.SetSetting("manager_settings", string(b)); err != nil {
		return err
	}
	return d.SaveAPISecret(apiSecret)
}

func (d *DB) SaveAPISecret(secret string) error {
	if secret == "" {
		if err := d.SetSetting("api_secret_enc", ""); err != nil {
			return err
		}
		return d.SetSetting("api_secret_hash", "")
	}
	enc, err := d.cipher.Encrypt(secret)
	if err != nil {
		return err
	}
	if err := d.SetSetting("api_secret_enc", enc); err != nil {
		return err
	}
	return d.SetSetting("api_secret_hash", hashToken(secret))
}

func (d *DB) LoadAPISecret() (string, error) {
	enc, ok, err := d.GetSetting("api_secret_enc")
	if err != nil || !ok || enc == "" {
		return "", err
	}
	dec, err := d.cipher.Decrypt(enc)
	if err != nil {
		return "", fmt.Errorf("decrypt api_secret: %w", err)
	}
	return dec, nil
}

func (d *DB) SaveAdminPasswordHash(hash string) error {
	return d.SetSetting("admin_password_hash", hash)
}

func (d *DB) SaveGlobalSubToken(tok string) error {
	enc, err := d.cipher.Encrypt(tok)
	if err != nil {
		return err
	}
	if err := d.SetSetting("global_sub_token_enc", enc); err != nil {
		return err
	}
	return d.SetSetting("global_sub_token_hash", hashToken(tok))
}

func (d *DB) VerifyGlobalSubToken(tok string) (bool, error) {
	if tok == "" {
		return false, nil
	}
	stored, ok, err := d.GetSetting("global_sub_token_hash")
	if err != nil || !ok {
		return false, err
	}
	return stored == hashToken(tok), nil
}

// --- Admin Sessions ---

func (d *DB) CreateSession(token string, expiresAt time.Time) error {
	_, err := d.sql.Exec(
		"INSERT OR REPLACE INTO admin_sessions(token_hash, expires_at, created_at) VALUES(?, ?, ?)",
		hashToken(token), expiresAt.UTC().Format(time.RFC3339), nowRFC3339(),
	)
	return err
}

func (d *DB) ValidSession(token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	var expStr string
	err := d.sql.QueryRow("SELECT expires_at FROM admin_sessions WHERE token_hash = ?", hashToken(token)).Scan(&expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil || time.Now().UTC().After(exp) {
		_, _ = d.sql.Exec("DELETE FROM admin_sessions WHERE token_hash = ?", hashToken(token))
		return false, nil
	}
	return true, nil
}

func (d *DB) DeleteSession(token string) error {
	_, err := d.sql.Exec("DELETE FROM admin_sessions WHERE token_hash = ?", hashToken(token))
	return err
}

func (d *DB) PruneExpiredSessions() error {
	_, err := d.sql.Exec("DELETE FROM admin_sessions WHERE expires_at < ?", nowRFC3339())
	return err
}

// --- Nodes ---

const nodeSelectCols = `
	id, name, custom_name, region, group_name, tags_json, note, sort_order, enabled,
	subscription_id, source_key,
	server_host, server_port, password_enc, transport, obfs_enabled, obfs_prefix,
	look, look_name, tcp_sni, tcp_insecure, fec_enabled, cc_enabled, via_enc,
	paths, mtu, tun_mtu, tun_addr, fec_gen, fec_min, fec_target, fec_harq,
	streams_tcp, streams_udp, reorder, reorder_hold, reorder_depth, keepalive,
	pmtu, calibrate, window, policy, max_rate, conn_window, hop, apps_smart_dns,
	socks_port, control_port, import_warnings_json,
	last_tcp_ok, last_tcp_rtt_ms, last_udp_ok, last_udp_rtt_ms, last_download_mbps, last_tested_at,
	total_bytes_up, total_bytes_down, created_at, updated_at
`

type rowScanner interface {
	Scan(dest ...any) error
}

func (d *DB) scanNode(s rowScanner) (node.Node, error) {
	var n node.Node
	var customName, enabled, obfsEn, tcpInsec, fecEn, ccEn, fecHARQ, stTCP, stUDP, reorder, pmtu, calib int
	var subID sql.NullInt64
	var tagsJSON, warnJSON, pwEnc, viaEnc string
	var tcpOK, udpOK sql.NullInt64
	err := s.Scan(
		&n.ID, &n.Name, &customName, &n.Region, &n.GroupName, &tagsJSON, &n.Note, &n.SortOrder, &enabled,
		&subID, &n.SourceKey,
		&n.ServerHost, &n.ServerPort, &pwEnc, &n.Transport, &obfsEn, &n.ObfsPrefix,
		&n.Look, &n.LookName, &n.TCPSNI, &tcpInsec, &fecEn, &ccEn, &viaEnc,
		&n.Paths, &n.MTU, &n.TunMTU, &n.TunAddr, &n.FECGen, &n.FECMin, &n.FECTarget, &fecHARQ,
		&stTCP, &stUDP, &reorder, &n.ReorderHold, &n.ReorderDepth, &n.Keepalive,
		&pmtu, &calib, &n.Window, &n.Policy, &n.MaxRate, &n.ConnWindow, &n.Hop, &n.AppsSmartDNS,
		&n.SocksPort, &n.ControlPort, &warnJSON,
		&tcpOK, &n.LastTCPRTTMs, &udpOK, &n.LastUDPRTTMs, &n.LastDownloadMbps, &n.LastTestedAt,
		&n.TotalBytesUp, &n.TotalBytesDown, &n.CreatedAt, &n.UpdatedAt,
	)
	if err != nil {
		return n, err
	}
	n.CustomName = customName != 0
	n.Enabled = enabled != 0
	n.ObfsEnabled = obfsEn != 0
	n.TCPInsecure = tcpInsec != 0
	n.FECEnabled = fecEn != 0
	n.CCEnabled = ccEn != 0
	n.FECHARQ = fecHARQ != 0
	n.StreamsTCP = stTCP != 0
	n.StreamsUDP = stUDP != 0
	n.Reorder = reorder != 0
	n.PMTU = pmtu != 0
	n.Calibrate = calib != 0
	if subID.Valid {
		v := subID.Int64
		n.SubscriptionID = &v
	}
	if tcpOK.Valid {
		v := tcpOK.Int64 != 0
		n.LastTCPOK = &v
	}
	if udpOK.Valid {
		v := udpOK.Int64 != 0
		n.LastUDPOK = &v
	}
	_ = json.Unmarshal([]byte(tagsJSON), &n.Tags)
	if n.Tags == nil {
		n.Tags = []string{}
	}
	_ = json.Unmarshal([]byte(warnJSON), &n.ImportWarnings)
	if n.ImportWarnings == nil {
		n.ImportWarnings = []string{}
	}
	if pwEnc != "" {
		pw, err := d.cipher.Decrypt(pwEnc)
		if err != nil {
			return n, fmt.Errorf("decrypt node %d password: %w", n.ID, err)
		}
		n.Password = pw
		n.HasPassword = pw != ""
	}
	if viaEnc != "" {
		via, err := d.cipher.Decrypt(viaEnc)
		if err != nil {
			return n, fmt.Errorf("decrypt node %d via: %w", n.ID, err)
		}
		n.Via = via
		n.HasVia = via != ""
	}
	return n, nil
}

func (d *DB) ListNodes() ([]node.Node, error) {
	rows, err := d.sql.Query("SELECT " + nodeSelectCols + " FROM nodes ORDER BY sort_order ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]node.Node, 0)
	for rows.Next() {
		n, err := d.scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ListStaticNodes returns nodes not managed by an upstream subscription (subscription_id IS NULL).
func (d *DB) ListStaticNodes() ([]node.Node, error) {
	rows, err := d.sql.Query("SELECT " + nodeSelectCols + " FROM nodes WHERE subscription_id IS NULL ORDER BY sort_order ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]node.Node, 0)
	for rows.Next() {
		n, err := d.scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (d *DB) GetNode(id int64) (node.Node, error) {
	row := d.sql.QueryRow("SELECT "+nodeSelectCols+" FROM nodes WHERE id = ?", id)
	n, err := d.scanNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

func (d *DB) CreateNode(n node.Node) (node.Node, error) {
	n.ApplyDefaults()
	pwEnc, err := d.cipher.Encrypt(n.Password)
	if err != nil {
		return n, err
	}
	viaEnc, err := d.cipher.Encrypt(n.Via)
	if err != nil {
		return n, err
	}
	tagsJSON, _ := json.Marshal(n.Tags)
	warnJSON, _ := json.Marshal(n.ImportWarnings)
	now := nowRFC3339()
	var subID any
	if n.SubscriptionID != nil {
		subID = *n.SubscriptionID
	}
	res, err := d.sql.Exec(`
		INSERT INTO nodes(
			name, custom_name, region, group_name, tags_json, note, sort_order, enabled,
			subscription_id, source_key,
			server_host, server_port, password_enc, transport, obfs_enabled, obfs_prefix,
			look, look_name, tcp_sni, tcp_insecure, fec_enabled, cc_enabled, via_enc,
			paths, mtu, tun_mtu, tun_addr, fec_gen, fec_min, fec_target, fec_harq,
			streams_tcp, streams_udp, reorder, reorder_hold, reorder_depth, keepalive,
			pmtu, calibrate, window, policy, max_rate, conn_window, hop, apps_smart_dns,
			socks_port, control_port, import_warnings_json, created_at, updated_at
		) VALUES (
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?,
			?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?
		)`,
		n.Name, boolToInt(n.CustomName), n.Region, n.GroupName, string(tagsJSON), n.Note, n.SortOrder, boolToInt(n.Enabled),
		subID, n.SourceKey,
		n.ServerHost, n.ServerPort, pwEnc, n.Transport, boolToInt(n.ObfsEnabled), n.ObfsPrefix,
		n.Look, n.LookName, n.TCPSNI, boolToInt(n.TCPInsecure), boolToInt(n.FECEnabled), boolToInt(n.CCEnabled), viaEnc,
		n.Paths, n.MTU, n.TunMTU, n.TunAddr, n.FECGen, n.FECMin, n.FECTarget, boolToInt(n.FECHARQ),
		boolToInt(n.StreamsTCP), boolToInt(n.StreamsUDP), boolToInt(n.Reorder), n.ReorderHold, n.ReorderDepth, n.Keepalive,
		boolToInt(n.PMTU), boolToInt(n.Calibrate), n.Window, n.Policy, n.MaxRate, n.ConnWindow, n.Hop, n.AppsSmartDNS,
		n.SocksPort, n.ControlPort, string(warnJSON), now, now,
	)
	if err != nil {
		return n, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return n, err
	}
	return d.GetNode(id)
}

func (d *DB) UpdateNode(n node.Node) (node.Node, error) {
	n.ApplyDefaults()
	pwEnc, err := d.cipher.Encrypt(n.Password)
	if err != nil {
		return n, err
	}
	viaEnc, err := d.cipher.Encrypt(n.Via)
	if err != nil {
		return n, err
	}
	tagsJSON, _ := json.Marshal(n.Tags)
	warnJSON, _ := json.Marshal(n.ImportWarnings)
	var subID any
	if n.SubscriptionID != nil {
		subID = *n.SubscriptionID
	}
	_, err = d.sql.Exec(`
		UPDATE nodes SET
			name=?, custom_name=?, region=?, group_name=?, tags_json=?, note=?, sort_order=?, enabled=?,
			subscription_id=?, source_key=?,
			server_host=?, server_port=?, password_enc=?, transport=?, obfs_enabled=?, obfs_prefix=?,
			look=?, look_name=?, tcp_sni=?, tcp_insecure=?, fec_enabled=?, cc_enabled=?, via_enc=?,
			paths=?, mtu=?, tun_mtu=?, tun_addr=?, fec_gen=?, fec_min=?, fec_target=?, fec_harq=?,
			streams_tcp=?, streams_udp=?, reorder=?, reorder_hold=?, reorder_depth=?, keepalive=?,
			pmtu=?, calibrate=?, window=?, policy=?, max_rate=?, conn_window=?, hop=?, apps_smart_dns=?,
			socks_port=?, control_port=?, import_warnings_json=?, updated_at=?
		WHERE id=?`,
		n.Name, boolToInt(n.CustomName), n.Region, n.GroupName, string(tagsJSON), n.Note, n.SortOrder, boolToInt(n.Enabled),
		subID, n.SourceKey,
		n.ServerHost, n.ServerPort, pwEnc, n.Transport, boolToInt(n.ObfsEnabled), n.ObfsPrefix,
		n.Look, n.LookName, n.TCPSNI, boolToInt(n.TCPInsecure), boolToInt(n.FECEnabled), boolToInt(n.CCEnabled), viaEnc,
		n.Paths, n.MTU, n.TunMTU, n.TunAddr, n.FECGen, n.FECMin, n.FECTarget, boolToInt(n.FECHARQ),
		boolToInt(n.StreamsTCP), boolToInt(n.StreamsUDP), boolToInt(n.Reorder), n.ReorderHold, n.ReorderDepth, n.Keepalive,
		boolToInt(n.PMTU), boolToInt(n.Calibrate), n.Window, n.Policy, n.MaxRate, n.ConnWindow, n.Hop, n.AppsSmartDNS,
		n.SocksPort, n.ControlPort, string(warnJSON), nowRFC3339(), n.ID,
	)
	if err != nil {
		return n, err
	}
	return d.GetNode(n.ID)
}

func (d *DB) DeleteNode(id int64) error {
	res, err := d.sql.Exec("DELETE FROM nodes WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteNodesBySubscription removes the nodes associated with the given subscription.
func (d *DB) DeleteNodesBySubscription(subscriptionID int64) error {
	_, err := d.sql.Exec("DELETE FROM nodes WHERE subscription_id = ?", subscriptionID)
	return err
}

func (d *DB) UsedPorts() (socks, control map[int]bool, err error) {
	socks = make(map[int]bool)
	control = make(map[int]bool)
	rows, err := d.sql.Query("SELECT socks_port, control_port FROM nodes")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sp, cp int
		if err := rows.Scan(&sp, &cp); err != nil {
			return nil, nil, err
		}
		if sp > 0 {
			socks[sp] = true
		}
		if cp > 0 {
			control[cp] = true
		}
	}
	return socks, control, rows.Err()
}

func (d *DB) UpdateNodeProbe(id int64, tcpOK *bool, tcpRTT int64, udpOK *bool, udpRTT int64, dlMbps *float64) error {
	now := nowRFC3339()
	if dlMbps != nil {
		_, err := d.sql.Exec("UPDATE nodes SET last_download_mbps=?, last_tested_at=?, updated_at=? WHERE id=?", *dlMbps, now, now, id)
		return err
	}
	var tOK, uOK any
	if tcpOK != nil {
		tOK = boolToInt(*tcpOK)
	}
	if udpOK != nil {
		uOK = boolToInt(*udpOK)
	}
	_, err := d.sql.Exec(`
		UPDATE nodes SET
			last_tcp_ok = COALESCE(?, last_tcp_ok),
			last_tcp_rtt_ms = CASE WHEN ? IS NOT NULL THEN ? ELSE last_tcp_rtt_ms END,
			last_udp_ok = COALESCE(?, last_udp_ok),
			last_udp_rtt_ms = CASE WHEN ? IS NOT NULL THEN ? ELSE last_udp_rtt_ms END,
			last_tested_at = ?, updated_at = ?
		WHERE id = ?
	`, tOK, tOK, tcpRTT, uOK, uOK, udpRTT, now, now, id)
	return err
}

func (d *DB) AddNodeTraffic(id int64, deltaUp, deltaDown uint64) error {
	if deltaUp == 0 && deltaDown == 0 {
		return nil
	}
	day := time.Now().Format("2006-01-02")
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec("UPDATE nodes SET total_bytes_up = total_bytes_up + ?, total_bytes_down = total_bytes_down + ? WHERE id = ?", deltaUp, deltaDown, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO daily_traffic(day, node_id, bytes_up, bytes_down) VALUES(?, ?, ?, ?)
		ON CONFLICT(day, node_id) DO UPDATE SET
			bytes_up = bytes_up + excluded.bytes_up,
			bytes_down = bytes_down + excluded.bytes_down
	`, day, id, deltaUp, deltaDown); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) TodayTrafficTotal() (up, down uint64, err error) {
	day := time.Now().Format("2006-01-02")
	err = d.sql.QueryRow("SELECT COALESCE(SUM(bytes_up), 0), COALESCE(SUM(bytes_down), 0) FROM daily_traffic WHERE day = ?", day).Scan(&up, &down)
	return up, down, err
}

func (d *DB) ListAllSecrets() ([]string, error) {
	secrets := make([]string, 0)
	if s, err := d.LoadSettings(); err == nil {
		if s.GlobalSubToken != "" {
			secrets = append(secrets, s.GlobalSubToken)
		}
		if s.APISecret != "" {
			secrets = append(secrets, s.APISecret)
		}
	} else if sec, serr := d.LoadAPISecret(); serr == nil && sec != "" {
		secrets = append(secrets, sec)
	}
	nodes, err := d.ListNodes()
	if err == nil {
		for _, n := range nodes {
			if n.Password != "" {
				secrets = append(secrets, n.Password)
			}
			if n.Via != "" {
				secrets = append(secrets, n.Via)
			}
		}
	}
	devs, err := d.ListDevices()
	if err == nil {
		for _, dev := range devs {
			if dev.SocksKey != "" {
				secrets = append(secrets, dev.SocksKey)
			}
			if dev.SubToken != "" {
				secrets = append(secrets, dev.SubToken)
			}
		}
	}
	return secrets, nil
}
