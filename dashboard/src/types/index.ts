export interface BackendProfile {
  id: string
  name: string
  baseUrl: string
  secret: string
}

export interface BackendMeta {
  status: string
  version: string
  api_version: string
  auth_mode: 'none' | 'secret'
  exposure_mode: 'local' | 'lan' | 'public'
  tls_enabled: boolean
  tls_fingerprint: string
  engine_ready: boolean
  engine_version: string
  config_path: string
  external_ui_ready: boolean
  capabilities: string[]
  os: string
  arch: string
}

export interface AuthStatus {
  auth_mode: 'none' | 'secret'
  secret_required: boolean
  initialized: boolean
  authenticated: boolean
}

export interface ExportRule {
  format: string
  output: string
  mode?: string
  user?: string
  target_group?: string
  inline?: boolean
}

export interface ExportedFile {
  format: string
  output: string
  mode: string
  user?: string
  bytes: number
}

export interface ConfigYAMLResponse {
  path: string
  yaml: string
}

export interface ExportPreviewResponse {
  format: string
  mode: 'local' | 'lan' | 'public'
  server_host: string
  tls_enabled: boolean
  tls_fingerprint: string
  sub_url: string
  content: string
  snippet: string
}

export interface RuntimeInfo {
  node_id: number
  state: 'stopped' | 'starting' | 'running' | 'sleeping' | 'error'
  pid: number
  started_at: string
  uptime_sec: number
  restart_count: number
  last_error: string
  rss_bytes: number
  control_addr: string
  backend_socks: string
  on_demand: boolean
}

export interface PathSnapshot {
  id: number
  active: boolean
  dead: boolean
  rtt_ms: number
  loss?: number
  sent: number
  received: number
}

export interface NodeTelemetry {
  node_id: number
  updated_at: string
  rate_up: number
  rate_down: number
  bytes_up: number
  bytes_down: number
  rtt_ms: number
  min_rtt_ms: number
  btlbw_mbps: number
  raw_loss_pct: number
  residual_loss_note: string
  fec_target: number
  delivered: number
  recovered: number
  fec_recovery_ratio: number
  window_lo: number
  window_hi: number
  max_wire: number
  secured: boolean
  path_count: number
  paths?: PathSnapshot[]
}

export interface NodeItem {
  id: number
  name: string
  custom_name: boolean
  region: string
  group_name: string
  tags: string[]
  note: string
  sort_order: number
  enabled: boolean
  subscription_id: number | null
  source_key: string

  server_host: string
  server_port: number
  password?: string
  has_password: boolean
  transport: string
  obfs_enabled: boolean
  obfs_prefix: string
  look: string
  look_name: string
  tcp_sni: string
  tcp_insecure: boolean
  fec_enabled: boolean
  cc_enabled: boolean
  via?: string
  has_via: boolean

  paths: number
  mtu: number
  tun_mtu: number
  tun_addr: string
  fec_gen: number
  fec_min: number
  fec_target: number
  fec_harq: boolean
  streams_tcp: boolean
  streams_udp: boolean
  reorder: boolean
  reorder_hold: string
  reorder_depth: number
  keepalive: string
  pmtu: boolean
  calibrate: boolean
  window: string
  policy: string
  max_rate: string
  conn_window: string
  hop: string
  apps_smart_dns: string

  socks_port: number
  control_port: number
  import_warnings: string[]

  last_tcp_ok: boolean | null
  last_tcp_rtt_ms: number
  last_udp_ok: boolean | null
  last_udp_rtt_ms: number
  last_download_mbps: number
  last_tested_at: string
  total_bytes_up: number
  total_bytes_down: number
  created_at: string
  updated_at: string

  runtime: RuntimeInfo
  telemetry?: NodeTelemetry
}

export interface OverviewSnapshot {
  ts: number
  total_nodes: number
  online_nodes: number
  sleeping_nodes: number
  error_nodes: number
  rate_up: number
  rate_down: number
  today_up: number
  today_down: number
  memory_bytes: number
  total_delivered: number
  total_recovered: number
  avg_rtt_ms: number
  avg_loss_pct: number
  nodes: Record<string, NodeTelemetry>
}

export interface EventItem {
  id: number
  level: string
  source: string
  node_id: number
  message: string
  created_at: string
}

export interface LogEntry {
  timestamp: string
  source: string
  node_id: number
  level: string
  message: string
}

export interface SubscriptionItem {
  id: number
  name: string
  url: string
  enabled: boolean
  interval_minutes: number
  last_updated: string
  last_status: string
  last_error: string
  node_count: number
  created_at: string
  updated_at: string
}

export interface SubscriptionHistory {
  id: number
  subscription_id: number
  status: string
  added_count: number
  updated_count: number
  removed_count: number
  total_count: number
  message: string
  created_at: string
}

export interface DeviceItem {
  id: number
  name: string
  socks_key: string
  sub_token: string
  note: string
  enabled: boolean
  last_seen_at: string
  created_at: string
  updated_at: string
}

export interface LANInterface {
  name: string
  ip: string
  family: string
  private: boolean
}

export interface EngineVersion {
  version: string
  path: string
  sha256: string
  wire_protocol: number
  fec_kernel: string
  source: string
  active: boolean
  installed_at: string
}

export interface ReleaseAsset {
  name: string
  download_url: string
  size: number
  digest?: string
}

export interface ReleaseInfo {
  tag_name: string
  version: string
  name: string
  published_at: string
  body: string
  asset?: ReleaseAsset
  checksums?: ReleaseAsset
  compatible: boolean
}

export interface Settings {
  web_listen: string
  sub_listen: string
  socks_port_start: number
  socks_port_end: number
  control_port_start: number
  control_port_end: number
  startup_mode: 'manual' | 'all' | 'on_demand'
  idle_timeout_sec: number
  max_retries: number
  lan_enabled: boolean
  lan_bind_addr: string
  lan_publish_host: string
  socks_allow_cidrs: string[]
  socks_no_key_ips: string[]
  probe_url: string
  udp_probe_target: string
  speedtest_url: string
  allow_private_sub_urls: boolean
  global_sub_token?: string
  active_engine_path: string
  active_engine_version: string

  api_enabled: boolean
  api_secret?: string
  api_cors_origins: string[]
  api_external_ui: string
  api_external_ui_url: string
  sub_enabled: boolean
  sub_base_url: string
  monitor_enabled: boolean
  engine_path: string
  engine_auto_download: boolean
  engine_version: string
  exposure_mode: 'local' | 'lan' | 'public'
  tls_enabled: boolean
  tls_cert_file: string
  tls_key_file: string
  tls_self_signed: boolean
  tls_sni: string
  exports: ExportRule[]
}

export interface SettingsUpdatePayload extends Omit<Settings, 'api_secret'> {
  api_secret?: string
  clear_api_secret?: boolean
}

export interface TrafficSample {
  id: number
  node_id: number
  ts: number
  bytes_up: number
  bytes_down: number
  rate_up: number
  rate_down: number
  rtt_ms: number
  loss_pct: number
  delivered: number
  recovered: number
}

export interface ProbeResult {
  node_id: number
  tcp_ok: boolean
  tcp_rtt_ms: number
  tcp_error?: string
  udp_ok: boolean
  udp_rtt_ms: number
  udp_error?: string
  download_mbps?: number
  tested_at: string
}
