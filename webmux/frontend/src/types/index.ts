export type TransportType = 'ssh' | 'mosh' | 'exec' | 'local';
export type SessionKind = 'terminal' | 'vnc' | 'rdp';
export type ConnectionState = 'connecting' | 'connected' | 'disconnected' | 'error';
export type WorkspaceName = 'terminals' | 'desktops' | 'agents' | string;
export type AgentSessionRole = 'attach' | 'scratch';
export type AgentRuntimeStatus = 'waiting' | 'working' | 'unknown' | 'stale';
export type AgentStatusSource = 'hook' | 'tmux' | 'webmux' | 'none';

export type ProgramState = 'idle' | 'working' | 'done' | 'blocked' | 'error';
export type ProgramStatusKind = 'permission' | 'question' | 'auth';

/** Program-reported status; untrusted terminal-emitted data, render as plain text only. */
export interface ProgramStatus {
  state: ProgramState;
  kind?: ProgramStatusKind;
  progress?: number;
  app?: string;
  title?: string;
  message?: string;
  source: 'reported';
  updated_at: string;
  stale: boolean;
  records: number;
}

export interface Session {
  managed_thread?: string;
  program_status?: ProgramStatus;
  recovery?: Pick<NonNullable<SessionRecovery['state']>, 'pending' | 'disposition'> &
    Partial<Pick<NonNullable<SessionRecovery['state']>, 'revision'>>;
	local_lifecycle?: {
	  contract: 'webmux-local-provider-lifecycle/v1';
	  state: 'review' | 'running' | 'unavailable' | 'requested' | 'uncertain' | 'stopped';
	  selection?: string;
	  operation_id?: string;
	};
  external_attachment?: boolean;
  id: string;
  kind: 'terminal';
  owner: string;
  transport: TransportType;
  host_id: string;
  hostname: string;
  port?: number;
  username: string;
  key_id: string;
  browser_local?: boolean;
  exec_command?: string;
  exec_argv?: string[];
  exec_cwd?: string;
  cols: number;
  rows: number;
  row: number;
  col: number;
  state: ConnectionState;
  created_at: string;
  updated_at: string;
  title: string;
  project_label?: string;
  persistent: boolean;
  minimized: boolean;
  workspace?: WorkspaceName;
  agent_id?: string;
  agent_role?: AgentSessionRole;
  agent_session_name?: string;
}

export interface RecoveryActivity {
  command?: string; cwd?: string; source: string; observed_at: string; running: boolean;
  replayable: boolean; cli?: string; cli_version?: string; native_session_id?: string;
  native_state_file?: string;
  native_evidence?: 'launch-selector' | 'process-state' | 'native-hook' | 'native-selection' | 'unavailable';
  configuration?: { version?: number; roots: Record<string, string>; executable?: { path: string; sha256: string }; manual_reason?: string };
}

export interface SessionRecovery {
  can_restart?: boolean; restart_selection?: string; project_label?: string; live?: boolean;
  waiting?: boolean; host_revision?: number; instance?: string; warning?: string;
  session_id: string; hostname: string; transport: string; lifecycle_owner: string;
  history: string; history_available: boolean; managed_review?: boolean; shell_ready: boolean; message: string;
  can_resume_cli: boolean; can_choose_native?: boolean; can_replay: boolean;
  state?: { revision: number; pending: boolean; disposition?: string; auto_resume: boolean; manager_message?: string;
    intent?: { id?: string; outcome: string };
    activity?: RecoveryActivity; transcripts?: string[];
    task?: { provider: string; native_session_id?: string; task_id?: string;
      status: 'in-progress' | 'complete' | 'paused' | 'blocked' | 'unknown'; reason?: string } };
}

export interface SessionCheckpoint {
  id: string;
  name: string;
  created_at?: string;
  automatic: boolean;
  can_restore: boolean;
}

export interface SessionCheckpointList {
  items: SessionCheckpoint[];
  can_create: boolean;
}

export interface RecoveryRequest {
  id: string; kind: 'native' | 'native-picker' | 'replay' | 'shell' | 'restart'; revision: number; host_revision: number;
  instance: string; confirm: boolean; context?: string; inspect?: boolean;
  native_session_id?: string;
}

export interface TerminalTheme {
  background?: string;
  foreground?: string;
  cursor?: string;
  cursorAccent?: string;
  selectionBackground?: string;
  black?: string;
  red?: string;
  green?: string;
  yellow?: string;
  blue?: string;
  magenta?: string;
  cyan?: string;
  white?: string;
  brightBlack?: string;
  brightRed?: string;
  brightGreen?: string;
  brightYellow?: string;
  brightBlue?: string;
  brightMagenta?: string;
  brightCyan?: string;
  brightWhite?: string;
}

export interface NamedTheme {
  name: string;
  theme: TerminalTheme;
}

export interface HostEntry {
  id: string;
  hostname: string;
  port: number;
  username: string;
  transport: TransportType;
  key_id: string;
  tags: string[];
  mosh_allowed: boolean;
  vnc_enabled: boolean;
  vnc_port: number;
  rdp_enabled: boolean;
  rdp_port: number;
}

export interface ManagedClient {
  id: string;
  owner: string;
  label: string;
  host_id?: string;
  online: boolean;
  last_seen?: string;
  snapshot?: { hostname: string; os: string; arch: string; cpus: number; load1?: number; at: string };
}

export interface AuthStatus {
  mode: 'none' | 'local';
  bootstrap_required: boolean;
}

export interface AuthMe {
  username: string;
  admin: boolean;
}

export interface AuthUserInfo {
  username: string;
  admin: boolean;
}

export interface WebSocketMessage {
  snapshot_profile?: string;
  snapshot_token?: string;
  type: 'viewer_heartbeat' | 'input' | 'resize' | 'output' | 'status' | 'focus' | 'viewer_join' | 'viewer_leave' | 'error' | 'transcript_toggle' | 'transcript_status' | 'browser_open' | 'browser_ack' | 'clipboard' | 'clipboard_read' | 'clipboard_reply' | 'input_error' | 'input_target' | 'program_status' | 'recovery_status';
  input_target?: string;
  session_id?: string;
  data?: string;
  cols?: number;
  rows?: number;
  state?: ConnectionState | ProgramState;
  recovery?: Session['recovery'];
  viewer_id?: string;
  viewer_count?: number;
  focus_owner?: string;
  message?: string;
  transcript_enabled?: boolean;
  minimized?: boolean;
  transcript_file?: string;
  url?: string;
  request_id?: string;
  cleared?: boolean;
  kind?: ProgramStatusKind;
  progress?: number;
  app?: string;
  title?: string;
  source?: 'reported';
  updated_at?: string;
  stale?: boolean;
  records?: number;
}

export interface CreateSessionRequest {
  host_id?: string;
  hostname?: string;
  port?: number;
  username: string;
  password?: string;
  key_id?: string;
  transport?: TransportType;
  // For exec transport: command template with {host}, {port}, {user} substitutions.
  // Falls back to WEBMUX_EXEC_COMMAND env var on the server if not set.
  exec_command?: string;
  cols?: number;
  rows?: number;
  row?: number;
  col?: number;
}

export interface AgentTmuxSession {
  name: string;
  agent_id: string;
  display_name: string;
  windows: number;
  attached: number;
  created_at?: string;
  last_output_at?: string;
  status: AgentRuntimeStatus;
  status_source: AgentStatusSource;
}

export interface AgentDefinition {
  id: string;
  label: string;
  plural_label: string;
  badge: string;
  tmux_socket: string;
  workspace: WorkspaceName;
  enabled: boolean;
}

export interface AgentsConfig {
  enabled: boolean;
  combined_pane: boolean;
  disable_in_multi_user_mode: boolean;
  definitions: AgentDefinition[];
}

export interface HostSwitcherHost {
  id: string;
  label?: string;
  hostname: string;
}

export interface HostSwitcherConfig {
  enabled: boolean;
  suffixes: string[];
  hosts: HostSwitcherHost[];
}

export interface AppFontFaceConfig {
  family: string;
  source: string;
  weight?: string | number;
  style?: string;
  display?: 'auto' | 'block' | 'swap' | 'fallback' | 'optional';
  url?: string;
}

export interface KeyEntry {
  id: string;
  type: string;
  private_key_path: string;
  encrypted: boolean;
  description: string;
}

export interface AppConfig {
  app: {
    name: string;
    http_port: number;
    /** Signed login lifetime; browser idle sign-out is configured separately. */
    login_lifetime_minutes?: number;
    https_port: number;
    secure_mode: boolean;
    trusted_http_allowed: boolean;
    default_term: {
      cols: number;
      rows: number;
      font_size: number;
      font_family?: string;
    };
    font_faces?: AppFontFaceConfig[];
    terminal_grid?: {
      max_cols?: number | null;
      max_rows?: number | null;
    };
    session_logging?: {
      enabled?: boolean;
    };
    coordination?: {
      enabled_providers?: string[];
      default_launch_provider?: 'webmux';
      default_view?: 'all' | 'webmux';
    };
    transport?: {
      prefer_mosh?: boolean;
      ssh_fallback?: boolean;
      mosh_server_path?: string;
    };
    ui?: {
      default_pane?: WorkspaceName;
      // Minutes of browser inactivity before sign-out; 0 or absent means Never.
      idle_timeout_minutes?: number;
      host_switcher?: HostSwitcherConfig;
    };
    agents?: AgentsConfig;
    // Set by WEBMUX_EXEC_COMMAND on the server; drives exec-transport defaults in the UI.
    exec_command?: string;
  };
}

export type DeepPartial<T> = {
  [P in keyof T]?: T[P] extends object ? DeepPartial<T[P]> : T[P];
};

export interface VncSession {
  vnc_username?: string;
  id: string;
  kind: 'vnc';
  owner: string;
  host_id: string;
  hostname: string;
  vnc_port: number;
  row: number;
  col: number;
  state: ConnectionState;
  created_at: string;
  updated_at: string;
  title: string;
  persistent: boolean;
}

export interface CreateVncSessionRequest {
  vnc_username?: string;
  host_id?: string;
  hostname?: string;
  vnc_port?: number;
  vnc_password?: string;
  row?: number;
  col?: number;
}

export interface RdpSession {
  id: string;
  kind: 'rdp';
  owner: string;
  host_id: string;
  hostname: string;
  rdp_port: number;
  rdp_username: string;
  rdp_domain: string;
  row: number;
  col: number;
  state: ConnectionState;
  created_at: string;
  updated_at: string;
  title: string;
  persistent: boolean;
}

export interface CreateRdpSessionRequest {
  host_id?: string;
  hostname?: string;
  rdp_port?: number;
  rdp_username?: string;
  rdp_password?: string;
  rdp_domain?: string;
  row?: number;
  col?: number;
}
