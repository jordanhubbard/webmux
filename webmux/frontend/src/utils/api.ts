export interface ResourceDevice { name: string; read_bytes_per_second: number | null; write_bytes_per_second: number | null }
export interface ResourceSample { at: string; cpu_percent: number | null; memory_used_bytes: number | null; memory_total_bytes: number | null; network: ResourceDevice[]; io: ResourceDevice[] }
export type ResourceRange = 'day' | 'week' | 'month';
export interface ResourceHistory { range: ResourceRange; start: string; end: string; interval_seconds: number; capacity: number; samples: ResourceSample[]; latest?: ResourceSample; storage: { engine: string; persistent: boolean; retention_days: number; error?: string } }
export interface StatisticsNode { id: string; name: string; error?: string; history?: ResourceHistory }
export interface HardwareMetric { value: number | null; source: string; reason?: string }
export interface HardwareSnapshot {
  observed_at: string; expires_at: string; os: string; arch: string;
  cpu: { logical_cpus: number; load_1m: HardwareMetric; utilization_percent: HardwareMetric };
  memory: { total_bytes: HardwareMetric; available_bytes: HardwareMetric; pressure_stall_percent_10s: HardwareMetric };
  swap: { total_bytes: HardwareMetric; used_bytes: HardwareMetric; in_bytes_per_second: HardwareMetric; out_bytes_per_second: HardwareMetric };
  disk: { scope: string; total_bytes: HardwareMetric; available_bytes: HardwareMetric };
  gpus: { id: string; model: string; utilization_percent: HardwareMetric; vram_total_bytes: HardwareMetric; vram_used_bytes: HardwareMetric }[];
  gpu_status: 'unknown' | 'observed';
}
export interface CoordinatorHardware { node_id: string; fresh: boolean; hardware: HardwareSnapshot }
import type { CoordinationStatus } from '../components/CoordinationDialog';
import type { MacBridgeStatus } from './macSession';
import type {
  AgentTmuxSession,
  AppConfig,
  AuthMe,
  AuthStatus,
  AuthUserInfo,
  CreateRdpSessionRequest,
  CreateSessionRequest,
  CreateVncSessionRequest,
  DeepPartial,
  HostEntry,
  ManagedClient,
  KeyEntry,
  AgentsConfig,
  RdpSession,
  Session,
  SessionRecovery,
  SessionCheckpointList,
  RecoveryRequest,
  VncSession,
} from '../types';
import { signalAuthExpired } from './authSession';

const API_BASE = '/api';

export interface ClaudeCoordinatorProfile { version:number; enabled:boolean; owner:string; native_uid:number; config_directory:string; session_ids:string[]; allow_advice:boolean }
export interface ClaudeCoordinatorConfiguration {profile:ClaudeCoordinatorProfile; supported:boolean; mode_active:boolean; scope:'conversation_advice'; native_version:string}

export interface OperatingMode { contract: 'webmux-operation-mode/v1'; mode: 'terminal' | 'coordinator'; revision: string; terminal_services: boolean; model_required: boolean; model_connection: string }

export interface EvaluatorEntry {
  sequence: number; at: string; kind: string; text: string;
  target?: string; input?: string; receipt?: string;
}
export interface EvaluatorView {
  mission: string; status: string; blocker?: string; blocker_code?: string; provider: string; model: string;
  last_observed?: string; next_evaluation?: string; entries: EvaluatorEntry[];
  omitted: number; calls_this_hour: number; model_calls_per_hour?: number; model_wait_reason?: 'call_limit' | 'cooldown';
}

export interface HandoffValidationPolicy {
 contract: 'webmux-handoff-validation-policy/v1';
 scope_sha256: string;
 timeout_seconds: number;
 checks: Array<{ command: string[]; binary_sha256: string }>;
}
export interface ManagedJobRequest { request_id: string; source_directory: string; goal: string; token_budget?: number }
export interface ManagedJobStatus { request_id: string; disposition: string; state: string; session_id?: string; working_directory?: string; binary?: string; arguments?: string[] }
export interface MigrationWorker {
 binary: string; binary_sha256: string; account_home: string;
 template_home: string; work_root: string; runtime_root: string;
}
export interface MigrationPolicy {
 worker?: MigrationWorker | null;
 allow_source: boolean;
 allow_receive: boolean;
 automatic: boolean;
 peers: string[];
 validation_policies: HandoffValidationPolicy[];
 revision: string;
 managed_linux_supported: boolean;
 path: string;
}
export type MigrationPolicyUpdate = Omit<MigrationPolicy, 'managed_linux_supported' | 'path'>;
export interface EvaluatorGuidance { content: string; revision: string; path: string; default_content: string }

export interface EvaluatorConnection {
 resume_paused_goals?: boolean;
 model_calls_per_hour: number; version: number; revision: string; provider: string; base_url: string; model: string; key_configured: boolean; configured: boolean;
}
export interface EvaluatorConnectionUpdate { resume_paused_goals?: boolean; model_calls_per_hour?: number; provider: string; base_url: string; model: string; revision?: string; api_key?: string; clear_api_key?: boolean }

export interface ExternalTmuxPreview {
  selection: string;
  server: string;
  session: string;
  target: string;
  status: 'unverified' | 'approved' | 'changed';
}

export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly body: unknown) { super(message); }
}

function getToken(): string | null {
  return localStorage.getItem('webmux_token');
}

function authHeaders(): HeadersInit {
  const token = getToken();
  return token ? { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' } : { 'Content-Type': 'application/json' };
}

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  let res: Response;
  try {
    res = await fetch(`${API_BASE}${path}`, {
      ...options,
      headers: {
        ...authHeaders(),
        ...(options.headers || {}),
      },
    });
  } catch {
    throw new Error('Cannot reach server');
  }

  if (!res.ok) {
    if (res.status === 401 && getToken()) signalAuthExpired();
    const err = await res.json().catch(() => ({ error: `${res.status} ${res.statusText}` }));
    throw new ApiError((err as { error?: string }).error || `${res.status} ${res.statusText}`, res.status, err);
  }

  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

export interface BrowserAction {
  action: string; profileId?: string; force?: boolean; url?: string; text?: string; key?: string; code?: string;
  keyCode?: number; modifiers?: number; x?: number; y?: number; deltaY?: number; deltaX?: number; target?: string;
  width?: number; height?: number; button?: string; buttons?: number; clickCount?: number;
  backward?: boolean; ignoreCache?: boolean; accept?: boolean; element?: string; files?: { name: string; data: string }[];
}
export interface BrowserPageText { nodes: { role: string; name: string; depth: number; element?: string; canFocus?: boolean; canActivate?: boolean }[]; truncated: boolean }
export interface BrowserFrame {
  pageText?: BrowserPageText;
  protocol?: number;
  control?: { owned: boolean; available: boolean; expiresAt?: string; token?: string };
  profileId?: string; profileName?: string;
  image?: string; url: string; target: string; tabs: { id: string; title: string }[]; error?: string;
  width?: number; height?: number; canBack?: boolean; canForward?: boolean;
  dialog?: { type: string; message: string; prompt: string };
  select?: { options: { value: string; label: string; selected: boolean; disabled: boolean }[] };
  fileChooser?: { multiple: boolean };
  downloads?: { id: string; name: string; state: string; bytes: number }[];
  file?: { name: string; data: string };
  clipboard?: string; found?: boolean;
}

export interface BrowserProfile { id: string; name: string }
let browserViewer = '';
const browserTokens = new Map<string, string>();
function browserIdentity(id: string) {
  if (!browserViewer) browserViewer = Array.from(crypto.getRandomValues(new Uint8Array(16)), value => value.toString(16).padStart(2, '0')).join('');
  return { viewer: browserViewer, controlToken: browserTokens.get(id) ?? '' };
}
async function browserAction(id: string, action: BrowserAction) {
  const result = await request<BrowserFrame>(`/sessions/${id}/browser`, { method: 'POST', body: JSON.stringify({ ...action, ...browserIdentity(id) }) });
  if (result.control?.owned && result.control.token) browserTokens.set(id, result.control.token);
  else browserTokens.delete(id);
  return result;
}

export interface PermissionResult {
  state: string; detail?: string; checked_at?: string;
  folders?: { name: string; state: string }[];
}
export interface MacSetup {
  skipped: boolean;
  status: {
    instance: string; supported: boolean; hostname: string; executable: string; permission_target: string;
    can_open_settings: boolean; local: PermissionResult; ssh: PermissionResult;
  };
}

export interface ConnectedServer { id: string; name: string }

export interface ManagedServer extends ConnectedServer { session_owner?: string; session_credential_ready?: boolean; expected_node_id?: string; saved_connections?: boolean; coordination_handoff?: boolean; coordination_work?: boolean; coordination_reservations?: boolean; coordination_messages?: boolean; coordination_owner?: string; url: string; allow_http: boolean; token_env: string; credential_ready: boolean; identity?: { node_id: string; owner: string; tls_key_sha256: string } }
export interface ServerGrant { credential_sharing?: boolean; kind?: 'server' | 'native-bridge'; native_bridge?: boolean; expires_at?: string; saved_connections?: boolean; coordination_handoff?: boolean; coordination_work?: boolean; coordination_reservations?: boolean; coordination_messages?: boolean; source_node_id?: string; source_owner?: string; coordination?: boolean; id: string; owner: string; token_env: string; credential_ready: boolean }
export interface DiscoveredNode { instance: string; claimed_id: string; host: string; address: string; port: number; tls: boolean; last_seen: string; expires: string }
export interface NodeDiscovery { contract: string; started: boolean; error: string; policy: { version: number; id: string; browse: boolean; advertise: boolean; interfaces: string[] | null }; candidates: DiscoveredNode[] }
export type CredentialConsumer = 'ai.openai' | 'ai.nvidia';
export interface SharedCredential { id: string; owner: string; name: string; consumer: CredentialConsumer; version: number; enabled: boolean }
export interface SharedCredentialGrant { active?: boolean; id: string; secret_id: string; enrollment_id: string; source_node: string; source_owner: string; consumer: CredentialConsumer }
export interface CredentialHubInfo {
 vault: { enabled: boolean; secrets: SharedCredential[]; grants: SharedCredentialGrant[]; audit: { at: string; operation: string; secret_id?: string; enrollment_id?: string; allowed: boolean }[] };
 binding: { id: string; peer: string; secret_id: string; consumer: CredentialConsumer } | null;
 storage_supported: boolean;
}
export interface ServerDirectory { servers: ManagedServer[]; grants: ServerGrant[] }
export interface ServerCredentialInput { token_env: string; credential: string }

export interface USBForwardingSpec { host: string; ssh_port: number; export_port: number; seconds: number }
export interface USBForwardingLease {
  id: string; spec: USBForwardingSpec;
  phase: 'pending' | 'starting' | 'ready' | 'stopping' | 'ended' | 'failed' | 'uncertain' | 'expired';
  created_at: string; expires_at: string; last_seen: string; remote_port: number;
  stop_requested: boolean; release_confirmed: boolean; stale: boolean;
}
export interface USBForwardingTicket { lease: USBForwardingLease; pair_code: string }

export interface MACProjectView {
  schema: 'webmux.mac.session-project-view.v1';
  subject: { node_id: string; owner: string; session_id: string; incarnation: string };
  standalone_history_state: string;
  source_state?: string;
  source_task_link_state?: string;
  source?: { schema: 'webmux.mac.source-observation.v1'; worktree: string; ref: string; commit: string; detached: boolean; dirty: boolean; observed_at: string } | null;
  roadmap_state?: string;
  roadmap?: { schema: 'webmux.mac.source-roadmap-observation.v1'; path: string; commit: string; blob: string; sha256: string; text: string; working_copy_dirty: boolean; task_link_state: string; observed_at: string } | null;
  project: {
    schema: 'webmux.mac.project-observation.v1'; project_key: string; observed_at: string;
    coverage: string; reported_total: number; next_offset: number | null;
    conflict_verdict: string; ordering_verdict: string; unavailable_tasks: number;
    unavailable_workers: number; adapter_omitted_tasks: number; upstream_omitted_tasks: number; withheld_dependencies: number;
    tasks: { task: { task_id: string; title: string; state: string; priority: number; owner_worker_id: string | null; attempt_count: number; lease_id: string | null; lease_observation: string; leased_until: string | null; authority_time: string; updated_at: string; observed_at: string };
      worker: { worker_id: string; worker_name: string; machine_id: string; machine_hostname: string; availability: string; worker_status: string; health_status: string; worker_last_seen: string; worker_updated_at: string; worker_deleted_at: string | null; machine_last_seen: string; freshness: string; observed_at: string } | null; worker_state: string }[];
    dependencies: { from_task_id: string; to_task_id: string; reported_verdict: string; reported_join_policy: string }[];
  };
  sessions: { session: { node_id: string; owner: string; session_id: string; incarnation: string }; execution_host: string; transport: string; availability: string; broker_active: boolean; mac_link_state: string; observed_at: string; projected_at: string; revoked_at: string | null; freshness: string }[];
}
async function getMACProject(sessionId: string, offset: number, signal?: AbortSignal): Promise<MACProjectView> {
  const value = await request<MACProjectView>(`/session-coordination/projects/${encodeURIComponent(sessionId)}?offset=${offset}`, { signal, cache: 'no-store' });
  if (value?.schema !== 'webmux.mac.session-project-view.v1' || value.subject?.session_id !== sessionId || value.project?.schema !== 'webmux.mac.project-observation.v1'
    || !Array.isArray(value.project.tasks) || !Array.isArray(value.project.dependencies) || !Array.isArray(value.sessions)) throw new Error('Project activity response is unavailable or belongs to another session');
  return value;
}

export interface SessionCoordinationPolicy { contract: 'webmux-session-coordination-policy/v1'; enabled: boolean }
async function getSessionCoordinationPolicy(signal?: AbortSignal): Promise<SessionCoordinationPolicy> {
  const value = await request<Partial<SessionCoordinationPolicy> | null>('/session-coordination/policy', { signal, cache: 'no-store' });
  if (value?.contract !== 'webmux-session-coordination-policy/v1' || typeof value.enabled !== 'boolean') {
    throw new Error('The server returned an invalid coordination policy');
  }
  return { contract: value.contract, enabled: value.enabled };
}

export const api = {
  getMACProject,
 getStatistics: (range: ResourceRange = 'day', signal?: AbortSignal) => request<{ nodes: StatisticsNode[]; observed_at: string }>(`/statistics?range=${range}`, { cache: 'no-store', signal }),
 attachManagedThread: (thread: string) => request<Session>(`/coordinator/managed-threads/${encodeURIComponent(thread)}/attach`, { method: 'POST', body: '{}' }),
 createManagedJob: (input: ManagedJobRequest) => request<ManagedJobStatus>('/coordinator/managed-sessions', { method: 'POST', body: JSON.stringify(input) }),
 getManagedJob: (id: string) => request<ManagedJobStatus>(`/coordinator/managed-sessions/${encodeURIComponent(id)}`, { cache: 'no-store' }),
 getMigrations: () => request<{ migrations: Array<{ plan: { proposal: { id: string } }; state: string; prerequisite?: string; message?: string }> }>('/coordinator/migrations', { cache: 'no-store' }),
 getMigrationPolicy: () => request<MigrationPolicy>('/coordinator/migration-policy', { cache: 'no-store' }),
 updateMigrationPolicy: (policy: MigrationPolicyUpdate) => request<MigrationPolicy>('/coordinator/migration-policy', { method: 'PUT', body: JSON.stringify(policy) }),
 getClaudeCoordinatorConfig:()=>request<ClaudeCoordinatorConfiguration>('/coordinator/claude/config',{cache:'no-store'}),
 updateClaudeCoordinatorConfig:(profile:ClaudeCoordinatorProfile)=>request<ClaudeCoordinatorProfile>('/coordinator/claude/config',{method:'PUT',body:JSON.stringify(profile)}),
 getClaudeCoordinatorSessions:()=>request<{sessions:{id:string;native_status:string}[];partial:boolean;scope:'conversation_advice';allow_advice:boolean}>('/coordinator/claude/sessions',{cache:'no-store'}),
 getCoordinatorHardware: (signal?: AbortSignal) => request<CoordinatorHardware>('/coordinator/hardware', { cache: 'no-store', signal }),
 getOperatingMode: () => request<OperatingMode>('/operation-mode', { cache: 'no-store' }),
 setOperatingMode: (mode: 'terminal' | 'coordinator', revision?: string) => request<OperatingMode>('/operation-mode', { method: 'PUT', body: JSON.stringify({ mode, ...(revision ? { revision } : {}) }) }),
  downloadEvaluatorAudit: async () => {
    const response = await fetch(`${API_BASE}/evaluator/audit`, { headers: authHeaders() });
    if (!response.ok) { if (response.status === 401 && getToken()) signalAuthExpired(); throw new Error('Audit download unavailable'); }
    const url = URL.createObjectURL(await response.blob());
    const link = document.createElement('a'); link.href = url; link.download = 'evaluator-audit.jsonl'; link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  },
  getEvaluatorGuidance: () => request<EvaluatorGuidance>('/evaluator/guidance', { cache: 'no-store' }),
  updateEvaluatorGuidance: (input: { content: string; revision?: string }) => request<EvaluatorGuidance>('/evaluator/guidance', { method: 'PUT', body: JSON.stringify(input) }),
  getEvaluatorConfig: () => request<EvaluatorConnection>('/evaluator/config'),
  updateEvaluatorConfig: (config: EvaluatorConnectionUpdate) => request<EvaluatorConnection>('/evaluator/config', { method: 'PUT', body: JSON.stringify(config) }),
  testEvaluatorConfig: () => request<{ ok: boolean; code: string; message: string; revision: string }>('/evaluator/config/test', { method: 'POST', body: '{}' }),
  getEvaluator: () => request<EvaluatorView>('/evaluator'),
  askEvaluator: (question: string) => request<EvaluatorView>('/evaluator/questions', { method: 'POST', body: JSON.stringify({ question }) }),
  repairEvaluator: (provider: string, model: string, key: string) => request<EvaluatorView>('/evaluator/intervention', { method: 'POST', body: JSON.stringify({ provider, model, key }) }),
  getSessionCoordinationPolicy,
  setSessionCoordinationPolicy: (enabled: boolean, signal?: AbortSignal) => request<void>('/session-coordination/policy', { method: 'PUT', signal, body: JSON.stringify({ enabled }) }),
  getUSBForwardings: (signal?: AbortSignal) => request<USBForwardingLease[]>('/usb-forwardings', { signal, cache: 'no-store' }),
  createUSBForwarding: (spec: USBForwardingSpec) => request<USBForwardingTicket>('/usb-forwardings', { method: 'POST', body: JSON.stringify(spec) }),
  stopUSBForwarding: (id: string) => request<USBForwardingLease>(`/usb-forwardings/${encodeURIComponent(id)}/stop`, { method: 'POST' }),

  getSessionRecoveryHistory: (id: string, signal: AbortSignal) => request<SessionRecovery>(`/session-recovery/${encodeURIComponent(id)}`, { cache: 'no-store', signal }),
  getSessionRecovery: (id: string) => request<SessionRecovery>(`/session-recovery/${encodeURIComponent(id)}?view=summary`, { cache: 'no-store' }),
  recoverSession: (id: string, input: RecoveryRequest) => request<{ outcome: string; code?: string }>(`/session-recovery/${encodeURIComponent(id)}`, { method: 'POST', body: JSON.stringify(input) }),
  getSessionCheckpoints: (id: string, signal?: AbortSignal) => request<SessionCheckpointList>(`/session-checkpoints/${encodeURIComponent(id)}`, { cache: 'no-store', signal }),
  editSessionCheckpoint: (id: string, checkpoint: string | null, name: string | null) => {
    const base = `/session-checkpoints/${encodeURIComponent(id)}`;
    const path = checkpoint ? `${base}/${encodeURIComponent(checkpoint)}` : base;
    if (name === null) return request<SessionCheckpointList>(path, { method: 'DELETE' });
    return request<SessionCheckpointList>(path, { method: checkpoint ? 'PATCH' : 'POST', body: JSON.stringify({ name }) });
  },
  restoreSessionCheckpoint: (id: string, checkpoint: string, input: RecoveryRequest) =>
    request<{ outcome: string }>(`/session-checkpoints/${encodeURIComponent(id)}/${encodeURIComponent(checkpoint)}/restore`, {
      method: 'POST', body: JSON.stringify(input),
    }),
  verifyServerIdentity: (id: string) => request<void>(`/servers/${encodeURIComponent(id)}/verify-identity`, { method: 'POST', body: '{}' }),
  getDiscoveredNodes: () => request<NodeDiscovery>('/discovered-nodes'),
  credentialAIChat: (message: string) => request<{ reply: string; model: string; source: string }>('/ai/chat', { method: 'POST', body: JSON.stringify({ message, history: [] }) }),
  getCredentialHub: () => request<CredentialHubInfo>('/credentials'),
  enableCredentialHub: () => request<void>('/credentials/setup', { method: 'POST', body: '{}' }),
  putSharedCredential: (id: string | null, value: { name: string; value: string; consumer: CredentialConsumer; enabled: boolean }) => request<SharedCredential>(id ? `/credentials/secrets/${encodeURIComponent(id)}` : '/credentials/secrets', { method: id ? 'PUT' : 'POST', body: JSON.stringify(value) }),
  deleteSharedCredential: (id: string) => request<void>(`/credentials/secrets/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  grantSharedCredential: (value: { secret_id: string; enrollment_id: string; consumer: CredentialConsumer }) => request<SharedCredentialGrant>('/credentials/grants', { method: 'POST', body: JSON.stringify(value) }),
  revokeSharedCredential: (id: string) => request<void>(`/credentials/grants/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getAvailableCredentials: (peer: string, consumer: CredentialConsumer) => request<SharedCredential[]>(`/credentials/peers/${encodeURIComponent(peer)}/available?consumer=${encodeURIComponent(consumer)}`),
  selectCredentialHub: (value: { peer: string; secret_id: string; consumer: CredentialConsumer }) => request<void>('/credentials/selection', { method: 'PUT', body: JSON.stringify(value) }),
  clearCredentialHub: () => request<void>('/credentials/selection', { method: 'DELETE' }),
  getServerDirectory: () => request<ServerDirectory>('/server-directory'),
  saveServer: (id: string, input: ServerCredentialInput & { session_credential?: string; expected_node_id?: string; saved_connections?: boolean; name: string; url: string; allow_http: boolean; coordination_owner?: string; coordination_messages?: boolean; coordination_handoff?: boolean; coordination_work?: boolean; coordination_reservations?: boolean }) => request<void>(`/servers/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(input) }),
  deleteServer: (id: string) => request<void>(`/servers/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  saveServerGrant: (id: string, input: ServerCredentialInput & { kind?: 'server' | 'native-bridge'; native_bridge?: boolean; expires_at?: string; saved_connections?: boolean; credential_sharing?: boolean; owner: string; coordination?: boolean; coordination_handoff?: boolean; coordination_work?: boolean; coordination_reservations?: boolean; coordination_messages?: boolean; source_node_id?: string; source_owner?: string }) => request<void>(`/server-grants/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(input) }),
  deleteServerGrant: (id: string) => request<void>(`/server-grants/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getMacBridge: () => request<MacBridgeStatus>('/mac/bridge'),
  getPeerMacBridge: (server: string) => request<MacBridgeStatus>(`/servers/${encodeURIComponent(server)}/mac/bridge`),
  getServers: () => request<{ version: number; servers: ConnectedServer[] }>('/servers'),
  getServerSessions: (server: string) => request<Session[]>(`/servers/${encodeURIComponent(server)}/sessions`),
  createServerSession: (server: string) => request<Session>(`/servers/${encodeURIComponent(server)}/sessions`, { method: 'POST', body: JSON.stringify({ transport: 'local' }) }),
  reconnectServerSession: (server: string, id: string) => request<Session>(`/servers/${encodeURIComponent(server)}/sessions/${encodeURIComponent(id)}/reconnect`, { method: 'POST', body: '{}' }),
  sendServerMessage: (server: string, id: string, message: string) => request<{ queued: boolean; processed: boolean }>(`/servers/${encodeURIComponent(server)}/sessions/${encodeURIComponent(id)}/messages`, { method: 'POST', body: JSON.stringify({ message }) }),
  getCoordination: (provider?: string, signal?: AbortSignal) => request<CoordinationStatus>(`/coordination${provider ? `?provider=${encodeURIComponent(provider)}` : ''}`, signal ? { signal } : undefined),
  attachCoordinatedSession: (sessionId: string) => request<Session>('/coordination/attach', { method: 'POST', body: JSON.stringify({ provider: 'webmux', sessionId }) }),
  getMacSetup: () => request<MacSetup>('/setup/macos'),
  macSetupAction: (action: string, transport?: 'local' | 'ssh') => request<PermissionResult | { ok?: boolean; restarting?: boolean }>('/setup/macos', { method: 'POST', body: JSON.stringify({ action, transport }) }),
  beginAuthHandoff: (id: string, authorization: string) => request<{ id: string; expires_in: number }>(`/sessions/${id}/auth-handoff`, { method: 'POST', body: JSON.stringify({ authorization }) }),
  deliverAuthHandoff: (id: string, ticket: string, callback: string) => request<{ delivered: boolean }>(`/sessions/${id}/auth-handoff`, { method: 'POST', body: JSON.stringify({ id: ticket, callback }) }),
  endAuthHandoff: (id: string, ticket: string) => request<void>(`/sessions/${id}/auth-handoff`, { method: 'DELETE', body: JSON.stringify({ id: ticket }) }),
  browserAction,
  endBrowser: async (id: string) => {
    await request<void>(`/sessions/${id}/browser`, { method: 'DELETE', body: JSON.stringify(browserIdentity(id)) });
    browserTokens.delete(id);
  },
  releaseBrowser: async (id: string) => {
    if (!browserTokens.has(id)) return;
    const identity = browserIdentity(id); browserTokens.delete(id);
    await request<BrowserFrame>(`/sessions/${id}/browser`, { method: 'POST', body: JSON.stringify({ action: 'release', ...identity }) });
  },
  getBrowserProfiles: (id: string) => request<BrowserProfile[]>(`/sessions/${id}/browser/profiles`),
  createBrowserProfile: (id: string, name: string) => request<BrowserProfile>(`/sessions/${id}/browser/profiles`, { method: 'POST', body: JSON.stringify({ name }) }),
  deleteBrowserProfile: (id: string, profileId: string) => request<void>(`/sessions/${id}/browser/profiles`, { method: 'DELETE', body: JSON.stringify({ profileId }) }),
  // Auth
  getAuthStatus: () => request<AuthStatus>('/auth/status'),
  login: (username: string, password: string) =>
    request<{ token: string; mode: string }>('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  bootstrap: (username: string, password: string) =>
    request<{ token: string; mode: string }>('/auth/bootstrap', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  refreshToken: () => request<{ token: string; mode: string }>('/auth/refresh', { method: 'POST' }),
  register: (username: string, password: string, admin = false) =>
    request<{ username: string; admin: boolean }>('/auth/register', {
      method: 'POST',
      body: JSON.stringify({ username, password, admin }),
    }),
  getMe: () => request<AuthMe>('/auth/me'),
  getUsers: () => request<AuthUserInfo[]>('/auth/users'),
  deleteUser: (username: string) =>
    request<void>(`/auth/users/${encodeURIComponent(username)}`, { method: 'DELETE' }),

  // Sessions
  getSessions: () => request<Session[]>('/sessions'),
  getSession: (id: string, reviewLocalStop = false) =>
    request<Session>(`/sessions/${id}${reviewLocalStop ? '?review_local_stop=true' : ''}`),
  stopLocalSession: (id: string, action: { id: string; selection: string; mode: 'stop' | 'inspect' | 'continue'; confirm: boolean }) =>
    request<{ outcome: 'stopped' | 'uncertain'; message?: string; session: Session }>(`/sessions/${id}/local-stop`, { method: 'POST', body: JSON.stringify(action) }),
  createSession: (req: CreateSessionRequest) =>
    request<Session>('/sessions', { method: 'POST', body: JSON.stringify(req) }),
  deleteSession: (id: string, preserveRecovery = false) =>
    request<void>(`/sessions/${id}${preserveRecovery ? '?preserve_recovery=true' : ''}`, { method: 'DELETE' }),
  getExternalAttachment: (id: string) => request<ExternalTmuxPreview>(`/session-external-attachments/${id}`),
  reconnectInactiveSession: (id: string) => request<Session>(`/sessions/${encodeURIComponent(id)}/reconnect`, {
    method: 'POST', body: JSON.stringify({ onlyIfInactive: true }),
  }),
  reconnectSession: (id: string, password?: string, externalSelection?: string) =>
    request<Session>(`/sessions/${id}/reconnect`, {
      method: 'POST',
      body: JSON.stringify({ password, externalSelection }),
    }),
  moveSession: (id: string, row: number, col: number) =>
    request<Session>(`/sessions/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({ row, col }),
    }),
  renameSession: (id: string, title: string) =>
    request<Session>(`/sessions/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({ title }),
    }),
  setSessionProject: (id: string, project_label: string) =>
    request<Session>(`/sessions/${id}`, { method: 'PATCH', body: JSON.stringify({ project_label }) }),
  setMinimized: (id: string, minimized: boolean) =>
    request<Session>(`/sessions/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({ minimized }),
    }),
  uploadTerminalFile: async (id: string, file: File, signal?: AbortSignal): Promise<{ path: string; name: string; size: number }> => {
    const headers: Record<string, string> = { 'Content-Type': 'application/octet-stream', 'X-Filename': encodeURIComponent(file.name) };
    const token = getToken();
    if (token) headers.Authorization = `Bearer ${token}`;
    const response = await fetch(`${API_BASE}/sessions/${encodeURIComponent(id)}/files`, { method: 'POST', headers, body: file, signal });
    if (!response.ok) {
      if (response.status === 401 && token) signalAuthExpired();
      const error = await response.json().catch(() => ({ error: `Upload failed (${response.status})` })) as { error?: string };
      throw new Error(error.error || 'Upload failed');
    }
    return response.json();
  },
  // Upload
  uploadFile: async (file: File): Promise<{ path: string; name: string; size: number }> => {
    const token = getToken();
    const headers: HeadersInit = {
      'Content-Type': 'application/octet-stream',
      'X-Filename': file.name,
    };
    if (token) headers['Authorization'] = `Bearer ${token}`;
    const res = await fetch(`${API_BASE}/upload`, {
      method: 'POST',
      headers,
      body: file,
    });
    if (!res.ok) {
      const err = await res.json().catch(() => ({ error: res.statusText }));
      throw new Error((err as { error?: string }).error || res.statusText);
    }
    return res.json();
  },
  // VNC Sessions
  getVncSessions: () => request<VncSession[]>('/vnc/sessions'),
  createVncSession: (req: CreateVncSessionRequest) =>
    request<VncSession>('/vnc/sessions', { method: 'POST', body: JSON.stringify(req) }),
  deleteVncSession: (id: string) =>
    request<void>(`/vnc/sessions/${id}`, { method: 'DELETE' }),
  reconnectVncSession: (id: string) =>
    request<VncSession>(`/vnc/sessions/${id}/reconnect`, { method: 'POST' }),
  moveVncSession: (id: string, row: number, col: number) =>
    request<VncSession>(`/vnc/sessions/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({ row, col }),
    }),

  // RDP Sessions
  getRdpSessions: () => request<RdpSession[]>('/rdp/sessions'),
  createRdpSession: (req: CreateRdpSessionRequest) =>
    request<RdpSession>('/rdp/sessions', { method: 'POST', body: JSON.stringify(req) }),
  deleteRdpSession: (id: string) =>
    request<void>(`/rdp/sessions/${id}`, { method: 'DELETE' }),
  reconnectRdpSession: (id: string) =>
    request<RdpSession>(`/rdp/sessions/${id}/reconnect`, { method: 'POST' }),
  moveRdpSession: (id: string, row: number, col: number) =>
    request<RdpSession>(`/rdp/sessions/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({ row, col }),
    }),

  // Hosts
  getHosts: () => request<HostEntry[]>('/hosts'),
  getClients: () => request<ManagedClient[]>('/clients'),
  bindClient: (hostId: string, pairCode: string) => request<{ client_id: string; host_id: string }>(`/hosts/${encodeURIComponent(hostId)}/client`, { method: 'POST', body: JSON.stringify({ pair_code: pairCode }) }),
  unbindClient: (hostId: string) => request<void>(`/hosts/${encodeURIComponent(hostId)}/client`, { method: 'DELETE' }),
  revokeClient: (clientId: string) => request<void>(`/clients/${encodeURIComponent(clientId)}`, { method: 'DELETE' }),
  refreshClient: (clientId: string) => request<ManagedClient['snapshot']>(`/clients/${encodeURIComponent(clientId)}/refresh`, { method: 'POST', body: '{}' }),
  associateSessionHost: (sessionId: string, hostId: string) => request<Session>(`/sessions/${encodeURIComponent(sessionId)}`, { method: 'PATCH', body: JSON.stringify({ host_id: hostId }) }),
  createHost: (host: Partial<HostEntry>) =>
    request<HostEntry>('/hosts', { method: 'POST', body: JSON.stringify(host) }),
  deleteHost: (id: string) =>
    request<void>(`/hosts/${id}`, { method: 'DELETE' }),

  // Keys
  getKeys: () => request<Pick<KeyEntry, 'id' | 'type' | 'encrypted' | 'description'>[]>('/keys'),

  // Config
  getConfig: () => request<AppConfig>('/config'),
  updateConfig: (config: DeepPartial<AppConfig>) =>
    request<AppConfig>('/config', { method: 'PUT', body: JSON.stringify(config) }),

  // Agent sessions
  getAgentConfig: () => request<AgentsConfig>('/agents/config'),
  getAllAgentSessions: () => request<AgentTmuxSession[]>('/agents/sessions'),
  getAgentSessions: (agentId: string) => request<AgentTmuxSession[]>(`/agents/${agentId}/sessions`),
  attachAgentSession: (agentId: string, req: { name: string; cols: number; rows: number }) =>
    request<Session>(`/agents/${agentId}/attach`, { method: 'POST', body: JSON.stringify(req) }),
  createAgentScratch: (agentId: string, req: { selectedName?: string; cols: number; rows: number }) =>
    request<Session>(`/agents/${agentId}/scratch`, { method: 'POST', body: JSON.stringify(req) }),
};

export function buildWsUrl(sessionId: string, presentationOperation?: string): string {
  const token = getToken();
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  const host = window.location.host;
  const query = token ? `?token=${encodeURIComponent(token)}` : '';
  const remote = /^@([a-zA-Z0-9_-]+)\/([a-zA-Z0-9_-]+)$/.exec(sessionId);
  if (presentationOperation && !/^[a-f0-9]{64}$/.test(presentationOperation)) throw new Error('Invalid presentation operation');
  const endpoint = presentationOperation ? '/api/presentation/views/' + presentationOperation + '/terminal' : remote ? `/api/servers/${remote[1]}/term/${remote[2]}` : `/api/term/${encodeURIComponent(sessionId)}`;
  return `${proto}//${host}${endpoint}${query}`;
}

export function buildVncWsUrl(sessionId: string): string {
  const token = getToken();
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  const host = window.location.host;
  const query = token ? `?token=${encodeURIComponent(token)}` : '';
  return `${proto}//${host}/api/vnc/ws/${sessionId}${query}`;
}

export function buildRdpWsUrl(sessionId: string): string {
  const token = getToken();
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  const host = window.location.host;
  const query = token ? `?token=${encodeURIComponent(token)}` : '';
  return `${proto}//${host}/api/rdp/ws/${sessionId}${query}`;
}

export interface PresentationWindow {
  window_id: string; window_incarnation: string; token: string; label: string;
}
export interface PresentationRequest {
  operation_id: string; view_id: string; session_id: string; title: string;
  phase: 'review' | 'queued' | 'claimed' | 'rendered' | 'rejected';
  requester: string; expires_at_ms: number;
}
export const presentationApi = {
  register: (label: string) => request<PresentationWindow>('/presentation/windows', { method: 'POST', body: JSON.stringify({ label }) }),
  poll: (receiver: PresentationWindow) => request<{ requests: PresentationRequest[] }>(
    '/presentation/windows/' + encodeURIComponent(receiver.window_id) + '/poll',
    { method: 'POST', headers: { 'X-WebMux-Window-Token': receiver.token } }),
  action: (receiver: PresentationWindow, operation: PresentationRequest, action: 'approve' | 'deny' | 'claim' | 'rendered') =>
    request<{ first: boolean; request: PresentationRequest }>(
      '/presentation/windows/' + encodeURIComponent(receiver.window_id) + '/actions', {
        method: 'POST', headers: { 'X-WebMux-Window-Token': receiver.token },
        body: JSON.stringify({ operation_id: operation.operation_id, action,
          ...(action === 'rendered' ? { view_id: operation.view_id, visible: true } : {}) }),
      }),
  close: (receiver: PresentationWindow) => request<void>(
    '/presentation/windows/' + encodeURIComponent(receiver.window_id) + '/close',
    { method: 'POST', headers: { 'X-WebMux-Window-Token': receiver.token } }),
};
