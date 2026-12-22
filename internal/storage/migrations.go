package storage

const schemaSQL = `
CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS subscriptions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	url TEXT NOT NULL UNIQUE,
	enabled INTEGER NOT NULL DEFAULT 1,
	interval_minutes INTEGER NOT NULL DEFAULT 360,
	last_updated TEXT NOT NULL DEFAULT '',
	last_status TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	node_count INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS subscription_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	subscription_id INTEGER NOT NULL,
	status TEXT NOT NULL,
	added_count INTEGER NOT NULL DEFAULT 0,
	updated_count INTEGER NOT NULL DEFAULT 0,
	removed_count INTEGER NOT NULL DEFAULT 0,
	total_count INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	FOREIGN KEY(subscription_id) REFERENCES subscriptions(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS nodes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	custom_name INTEGER NOT NULL DEFAULT 0,
	region TEXT NOT NULL DEFAULT '',
	group_name TEXT NOT NULL DEFAULT '默认分组',
	tags_json TEXT NOT NULL DEFAULT '[]',
	note TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL DEFAULT 1,
	subscription_id INTEGER,
	source_key TEXT NOT NULL DEFAULT '',

	-- Server-matched parameters
	server_host TEXT NOT NULL,
	server_port INTEGER NOT NULL,
	password_enc TEXT NOT NULL DEFAULT '',
	transport TEXT NOT NULL DEFAULT 'udp',
	obfs_enabled INTEGER NOT NULL DEFAULT 1,
	obfs_prefix TEXT NOT NULL DEFAULT 'tls',
	look TEXT NOT NULL DEFAULT '',
	look_name TEXT NOT NULL DEFAULT '',
	tcp_sni TEXT NOT NULL DEFAULT '',
	tcp_insecure INTEGER NOT NULL DEFAULT 0,
	fec_enabled INTEGER NOT NULL DEFAULT 1,
	cc_enabled INTEGER NOT NULL DEFAULT 0,
	via_enc TEXT NOT NULL DEFAULT '',

	-- Client-tunable parameters
	paths INTEGER NOT NULL DEFAULT 1,
	mtu INTEGER NOT NULL DEFAULT 1452,
	tun_mtu INTEGER NOT NULL DEFAULT 1380,
	tun_addr TEXT NOT NULL DEFAULT '10.9.0.2/24',
	fec_gen INTEGER NOT NULL DEFAULT 16,
	fec_min INTEGER NOT NULL DEFAULT 1,
	fec_target REAL NOT NULL DEFAULT 0.001,
	fec_harq INTEGER NOT NULL DEFAULT 1,
	streams_tcp INTEGER NOT NULL DEFAULT 1,
	streams_udp INTEGER NOT NULL DEFAULT 0,
	reorder INTEGER NOT NULL DEFAULT 1,
	reorder_hold TEXT NOT NULL DEFAULT '',
	reorder_depth INTEGER NOT NULL DEFAULT 0,
	keepalive TEXT NOT NULL DEFAULT '15s',
	pmtu INTEGER NOT NULL DEFAULT 1,
	calibrate INTEGER NOT NULL DEFAULT 1,
	window TEXT NOT NULL DEFAULT 'auto',
	policy TEXT NOT NULL DEFAULT 'auto',
	max_rate TEXT NOT NULL DEFAULT '',
	conn_window TEXT NOT NULL DEFAULT '',
	hop TEXT NOT NULL DEFAULT '',
	apps_smart_dns TEXT NOT NULL DEFAULT '1.1.1.1',

	-- Runtime & persisted port assignment
	socks_port INTEGER NOT NULL UNIQUE,
	control_port INTEGER NOT NULL UNIQUE,
	import_warnings_json TEXT NOT NULL DEFAULT '[]',
	last_tcp_ok INTEGER,
	last_tcp_rtt_ms INTEGER NOT NULL DEFAULT 0,
	last_udp_ok INTEGER,
	last_udp_rtt_ms INTEGER NOT NULL DEFAULT 0,
	last_download_mbps REAL NOT NULL DEFAULT 0,
	last_tested_at TEXT NOT NULL DEFAULT '',
	total_bytes_up INTEGER NOT NULL DEFAULT 0,
	total_bytes_down INTEGER NOT NULL DEFAULT 0,

	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	FOREIGN KEY(subscription_id) REFERENCES subscriptions(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_nodes_sub_id ON nodes(subscription_id);
CREATE INDEX IF NOT EXISTS idx_nodes_sort ON nodes(sort_order, id);

CREATE TABLE IF NOT EXISTS devices (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	socks_key_enc TEXT NOT NULL,
	sub_token_enc TEXT NOT NULL,
	sub_token_hash TEXT NOT NULL UNIQUE,
	note TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	last_seen_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS traffic_samples (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	node_id INTEGER NOT NULL DEFAULT 0,
	ts INTEGER NOT NULL,
	bytes_up INTEGER NOT NULL DEFAULT 0,
	bytes_down INTEGER NOT NULL DEFAULT 0,
	rate_up REAL NOT NULL DEFAULT 0,
	rate_down REAL NOT NULL DEFAULT 0,
	rtt_ms REAL NOT NULL DEFAULT 0,
	loss_pct REAL NOT NULL DEFAULT 0,
	delivered INTEGER NOT NULL DEFAULT 0,
	recovered INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_traffic_node_ts ON traffic_samples(node_id, ts);
CREATE INDEX IF NOT EXISTS idx_traffic_ts ON traffic_samples(ts);

CREATE TABLE IF NOT EXISTS events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	level TEXT NOT NULL,
	source TEXT NOT NULL,
	node_id INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_events_created ON events(id DESC);

CREATE TABLE IF NOT EXISTS engine_versions (
	version TEXT PRIMARY KEY,
	path TEXT NOT NULL,
	sha256 TEXT NOT NULL DEFAULT '',
	wire_protocol INTEGER NOT NULL DEFAULT 0,
	fec_kernel TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT 'official',
	active INTEGER NOT NULL DEFAULT 0,
	installed_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS daily_traffic (
	day TEXT NOT NULL,
	node_id INTEGER NOT NULL,
	bytes_up INTEGER NOT NULL DEFAULT 0,
	bytes_down INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY(day, node_id)
);

CREATE TABLE IF NOT EXISTS admin_sessions (
	token_hash TEXT PRIMARY KEY,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);
`

func (d *DB) migrate() error {
	_, err := d.sql.Exec(schemaSQL)
	return err
}
