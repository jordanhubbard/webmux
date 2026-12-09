import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ServersDialog } from '@frontend/components/ServersDialog';

const mocks = vi.hoisted(() => ({ policy: vi.fn(), setPolicy: vi.fn(), verifyIdentity: vi.fn(), discovery: vi.fn(), directory: vi.fn(), save: vi.fn(), remove: vi.fn(), sessions: vi.fn(), grant: vi.fn(), removeGrant: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: { getSessionCoordinationPolicy: mocks.policy, setSessionCoordinationPolicy: mocks.setPolicy, verifyServerIdentity: mocks.verifyIdentity, getDiscoveredNodes: mocks.discovery, getServerDirectory: mocks.directory, saveServer: mocks.save, deleteServer: mocks.remove, getServerSessions: mocks.sessions, saveServerGrant: mocks.grant, deleteServerGrant: mocks.removeGrant } }));
const peer = { id: 'remote', name: 'Builder', url: 'https://builder', allow_http: false, token_env: 'BUILDER_TOKEN', credential_ready: false };
beforeEach(() => {
  vi.clearAllMocks();
  mocks.policy.mockResolvedValue({ contract: 'webmux-session-coordination-policy/v1', enabled: true });
  mocks.setPolicy.mockResolvedValue(undefined);
  mocks.verifyIdentity.mockResolvedValue(undefined);
  mocks.discovery.mockResolvedValue({ started: true, error: '', policy: { browse: true }, candidates: [] });
  mocks.directory.mockResolvedValue({ servers: [peer], grants: [] });
  mocks.save.mockResolvedValue(undefined); mocks.grant.mockResolvedValue(undefined); mocks.remove.mockResolvedValue(undefined);
});

describe('server management', () => {
  it('keeps assignment coordination separate from summary and reservation permissions', async () => {
    render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn().mockResolvedValue(undefined)} currentUser="owner" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Add incoming grant' }));
    const work = screen.getByLabelText('Allow incoming assignment coordination');
    expect(work).not.toBeChecked();
    expect(work).toBeDisabled();
    fireEvent.click(screen.getByLabelText('Allow project coordination summaries'));
    expect(work).toBeEnabled();
    expect(work).not.toBeChecked();
    fireEvent.click(work);
    expect(screen.getByLabelText('Allow incoming shared worker reservations')).not.toBeChecked();
    fireEvent.change(screen.getByLabelText('Grant name'), { target: { value: 'assignment-source' } });
    fireEvent.change(screen.getByLabelText('Credential', { exact: true }), { target: { value: 'w'.repeat(40) } });
    fireEvent.change(screen.getByLabelText('Sending node ID'), { target: { value: 'a'.repeat(32) } });
    fireEvent.change(screen.getByLabelText('Sending account'), { target: { value: 'source-owner' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save grant' }));
    await waitFor(() => expect(mocks.grant).toHaveBeenCalledWith('assignment-source', expect.objectContaining({ coordination: true, coordination_work: true, coordination_messages: false, coordination_reservations: false, source_node_id: 'a'.repeat(32), source_owner: 'source-owner' })));
  });
  it('requires a verified mapped peer for outgoing assignment coordination', async () => {
    mocks.directory.mockResolvedValue({ servers: [{ ...peer, coordination_owner: 'owner', identity: { node_id: 'b'.repeat(32), owner: 'destination', tls_key_sha256: 'c'.repeat(64) } }], grants: [] });
    render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn().mockResolvedValue(undefined)} currentUser="owner" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Edit Builder' }));
    const work = screen.getByLabelText('Allow assignment coordination with this peer');
    expect(work).not.toBeChecked();
    fireEvent.click(work);
    fireEvent.change(screen.getByLabelText('Coordination account on this server'), { target: { value: '' } });
    expect(work).toBeDisabled();
    expect(work).not.toBeChecked();
    fireEvent.change(screen.getByLabelText('Coordination account on this server'), { target: { value: 'owner' } });
    fireEvent.click(work);
    fireEvent.click(screen.getByRole('button', { name: 'Save server' }));
    await waitFor(() => expect(mocks.save).toHaveBeenCalledWith('remote', expect.objectContaining({ coordination_work: true, coordination_reservations: false, coordination_owner: 'owner' })));
  });
  it('adds the first peer and discards its transient credential after saving', async () => {
    mocks.directory.mockResolvedValue({ servers: [], grants: [] });
    const changed = vi.fn().mockResolvedValue(undefined);
    render(<ServersDialog onClose={vi.fn()} onChanged={changed} currentUser="owner" />);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add server' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Add server' }));
    fireEvent.change(screen.getByLabelText('Name (optional)'), { target: { value: 'New host' } });
    fireEvent.change(screen.getByLabelText('Server URL'), { target: { value: 'https://new' } });
    fireEvent.change(screen.getByLabelText('Credential', { exact: true }), { target: { value: 'a'.repeat(40) } });
    fireEvent.click(screen.getByRole('button', { name: 'Save server' }));
    await waitFor(() => expect(mocks.save).toHaveBeenCalledWith('new', { saved_connections: false, name: 'New host', url: 'https://new', allow_http: false, coordination_owner: '', coordination_messages: false, coordination_work: false, coordination_handoff: false, coordination_reservations: false, token_env: '', credential: 'a'.repeat(40) }));
    await waitFor(() => expect(changed).toHaveBeenCalled());
    expect(screen.queryByDisplayValue('a'.repeat(40))).not.toBeInTheDocument();
  });
  it('repairs a missing credential and reports saved-peer connection errors', async () => {
    mocks.sessions.mockRejectedValue(new Error('Peer rejected credential'));
    render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn().mockResolvedValue(undefined)} currentUser="owner" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Test connection to Builder' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Peer rejected credential');
    fireEvent.click(screen.getByRole('button', { name: 'Edit Builder' }));
    expect(screen.queryByLabelText('ID')).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('Server URL'), { target: { value: 'https://moved' } });
    const credential = screen.getByLabelText('Replacement credential');
    expect(credential).toHaveAttribute('type', 'password');
    expect(credential).toHaveValue('');
    fireEvent.change(credential, { target: { value: 'b'.repeat(40) } });
    fireEvent.change(screen.getByLabelText('Name (optional)'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save server' }));
    await waitFor(() => expect(mocks.save).toHaveBeenCalledWith('remote', expect.objectContaining({ name: 'moved', url: 'https://moved', credential: 'b'.repeat(40), token_env: 'BUILDER_TOKEN' })));
  });
  it('creates an incoming grant with the intended local owner', async () => {
    render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn().mockResolvedValue(undefined)} currentUser="owner" />);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add incoming grant' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Add incoming grant' }));
    expect(screen.getByLabelText('Session owner')).toHaveValue('owner');
    fireEvent.change(screen.getByLabelText('Grant name'), { target: { value: 'controller' } });
    fireEvent.change(screen.getByLabelText('Credential', { exact: true }), { target: { value: 'c'.repeat(40) } });
    fireEvent.click(screen.getByRole('button', { name: 'Save grant' }));
    await waitFor(() => expect(mocks.grant).toHaveBeenCalledWith('controller', { kind: 'server', native_bridge: false, saved_connections: false, owner: 'owner', credential_sharing: false, coordination: false, coordination_messages: false, coordination_work: false, coordination_handoff: false, coordination_reservations: false, source_node_id: '', source_owner: '', credential: 'c'.repeat(40), token_env: '' }));
  });
});

it('opens the add editor directly from the cluster shortcut', async () => {
  render(<ServersDialog initiallyAddServer onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  expect(screen.queryByLabelText('ID')).not.toBeInTheDocument();
  expect(screen.getByLabelText('Server URL')).toHaveValue('');
  expect(screen.getByRole('button', { name: 'Save server' })).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(await screen.findByRole('button', { name: 'Edit Builder' })).toBeVisible();
});

it('removes a peer only after confirmation and refreshes the directory', async () => {
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
  const changed = vi.fn().mockResolvedValue(undefined);
  try {
    render(<ServersDialog onClose={vi.fn()} onChanged={changed} currentUser="owner" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Remove Builder' }));
    expect(mocks.remove).not.toHaveBeenCalled();
    confirm.mockReturnValue(true);
    mocks.directory.mockResolvedValue({ servers: [], grants: [] });
    fireEvent.click(screen.getByRole('button', { name: 'Remove Builder' }));
    await waitFor(() => expect(changed).toHaveBeenCalledOnce());
    expect(mocks.remove).toHaveBeenCalledWith('remote');
    expect(await screen.findByText(/No server peers configured/)).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Refresh directory' }));
    await waitFor(() => expect(changed).toHaveBeenCalledTimes(2));
  } finally { confirm.mockRestore(); }
});

it.each([
  ['https://builder:8443', 'builder-8443', 'builder:8443'],
  ['https://builder', 'builder', 'builder'],
  ['https://local', 'local-2', 'local'],
  ['https://Builder:9443', 'builder-9443-2', 'builder:9443'],
  ['https://all', 'all-2', 'all'],
  ['https://_builder', 'builder', '_builder'],
  ['https://[::1]:8443', '1-8443', '[::1]:8443'],
  ['https://[fe80::100%25wctl]:8443', 'fe80-100-25wctl-8443', '[fe80::100%25wctl]:8443'],
  ['https://controller', 'controller-2', 'controller'],
  [`https://${'a'.repeat(63)}.example.net`, 'a'.repeat(56), `${'a'.repeat(63)}.example.net`],
])('derives a unique ID and default name from %s', async (url, id, name) => {
  mocks.directory.mockResolvedValue({ servers: [peer, { ...peer, id: 'builder-9443' }], grants: [{ id: 'controller', owner: 'owner' }] });
  render(<ServersDialog initiallyAddServer onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save server' })).toBeEnabled());
  fireEvent.change(screen.getByLabelText('Server URL'), { target: { value: url } });
  fireEvent.click(screen.getByRole('button', { name: 'Save server' }));
  await waitFor(() => expect(mocks.save).toHaveBeenCalledWith(id, expect.objectContaining({ name, url })));
});

it('shows untrusted discovered candidates without enrolling them or enabling HTTP', async () => {
  mocks.discovery.mockResolvedValue({ started: true, error: '', policy: { browse: true }, candidates: [
    { instance: 'WebMux-candidate', claimed_id: 'a'.repeat(32), host: 'nearby.local', address: '192.0.2.10', port: 8081, tls: false },
  ] });
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  fireEvent.click(await screen.findByRole('button', { name: 'Configure connection to nearby.local' }));
  expect(mocks.save).not.toHaveBeenCalled();
  expect(mocks.grant).not.toHaveBeenCalled();
  expect(screen.getByLabelText('Server URL')).toHaveValue('http://nearby.local:8081');
  expect(screen.getByLabelText('Allow HTTP for a trusted private network or tunnel')).not.toBeChecked();
  expect(screen.getByLabelText('Credential', { exact: true })).toHaveValue('');
});

it('preserves manual configuration when network discovery is unavailable', async () => {
  mocks.discovery.mockRejectedValue(new Error('Multicast unavailable'));
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  expect(await screen.findByText('Cannot load network discovery. Manual connections remain available.')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Add server' })).toBeEnabled();
  expect(screen.getByRole('button', { name: 'Edit Builder' })).toBeEnabled();
});

it('verifies the enrolled node and receiving account before showing its pin', async () => {
  const readyPeer = { ...peer, credential_ready: true };
  mocks.directory.mockResolvedValue({ servers: [readyPeer], grants: [] });
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  const verify = await screen.findByRole('button', { name: 'Verify identity of Builder' });
  mocks.directory.mockResolvedValue({ servers: [{ ...readyPeer, identity: { node_id: 'a'.repeat(32), owner: 'owner', tls_key_sha256: 'b'.repeat(64) } }], grants: [] });
  fireEvent.click(verify);
  await waitFor(() => expect(mocks.verifyIdentity).toHaveBeenCalledWith('remote'));
  expect(await screen.findByText(/Verified node: a+ · Account: owner/)).toBeVisible();
  expect(mocks.save).not.toHaveBeenCalled();
});

it('keeps the original identity visible when verification fails', async () => {
  mocks.directory.mockResolvedValue({ servers: [{ ...peer, credential_ready: true, identity: { node_id: 'a'.repeat(32), owner: 'owner', tls_key_sha256: 'b'.repeat(64) } }], grants: [] });
  mocks.verifyIdentity.mockRejectedValue(new Error('Original identity no longer matches'));
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  fireEvent.click(await screen.findByRole('button', { name: 'Verify identity of Builder' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Original identity no longer matches');
  expect(screen.getByText(/Verified node: a+ · Account: owner/)).toBeVisible();
  expect(mocks.save).not.toHaveBeenCalled();
});


describe('coordination sharing authorization', () => {
  it('requires a verified node before showing the local account mapping', async () => {
    render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Edit Builder' }));
    expect(screen.queryByLabelText('Coordination account on this server')).not.toBeInTheDocument();
    expect(screen.getByText(/Verify the HTTPS node identity after saving/)).toBeVisible();
  });
  it('saves an explicit local-account mapping for an enrolled peer', async () => {
    mocks.directory.mockResolvedValue({ servers: [{ ...peer, identity: { node_id: 'a'.repeat(32), owner: 'remote-owner', tls_key_sha256: 'b'.repeat(64) } }], grants: [] });
    render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Edit Builder' }));
    expect(screen.getByLabelText('Coordination account on this server')).toHaveValue('');
    fireEvent.change(screen.getByLabelText('Coordination account on this server'), { target: { value: 'owner' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save server' }));
    await waitFor(() => expect(mocks.save).toHaveBeenCalledWith('remote', expect.objectContaining({ coordination_owner: 'owner' })));
  });
  it('keeps existing incoming grants terminal-only until sharing is selected', async () => {
    mocks.directory.mockResolvedValue({ servers: [], grants: [{ id: 'incoming', owner: 'owner', token_env: 'TOKEN', credential_ready: true }] });
    render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Edit grant incoming' }));
    expect(screen.getByLabelText('Allow project coordination summaries')).not.toBeChecked();
    fireEvent.click(screen.getByLabelText('Allow project coordination summaries'));
    fireEvent.click(screen.getByRole('button', { name: 'Save grant' }));
    await waitFor(() => expect(mocks.grant).toHaveBeenCalledWith('incoming', expect.objectContaining({ owner: 'owner', coordination: true })));
  });
});

it('requires explicit message scope in the incoming grant editor', async () => {
  mocks.directory.mockResolvedValue({ servers: [], grants: [{ id: 'incoming', owner: 'owner', token_env: 'TOKEN', credential_ready: true }] });
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  fireEvent.click(await screen.findByRole('button', { name: 'Edit grant incoming' }));
  expect(screen.getByLabelText('Allow incoming coordination messages')).toBeDisabled();
  fireEvent.click(screen.getByLabelText('Allow project coordination summaries'));
  fireEvent.click(screen.getByLabelText('Allow incoming coordination messages'));
  fireEvent.change(screen.getByLabelText('Sending node ID'), { target: { value: 'a'.repeat(32) } });
  fireEvent.change(screen.getByLabelText('Sending account'), { target: { value: 'sender-account' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save grant' }));
  await waitFor(() => expect(mocks.grant).toHaveBeenCalledWith('incoming', expect.objectContaining({ coordination: true, coordination_messages: true, source_node_id: 'a'.repeat(32), source_owner: 'sender-account' })));
});

it('binds worker permission separately from inbox messages', async () => {
 mocks.directory.mockResolvedValue({servers:[],grants:[{id:'incoming',owner:'owner',token_env:'TOKEN',credential_ready:true}]});
 render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
 fireEvent.click(await screen.findByRole('button',{name:'Edit grant incoming'}));
 expect(screen.getByLabelText('Allow incoming shared worker reservations')).toBeDisabled();
 fireEvent.click(screen.getByLabelText('Allow project coordination summaries'));
 fireEvent.click(screen.getByLabelText('Allow incoming shared worker reservations'));
 expect(screen.getByLabelText('Allow incoming coordination messages')).not.toBeChecked();
 fireEvent.change(screen.getByLabelText('Sending node ID'),{target:{value:'a'.repeat(32)}});
 fireEvent.change(screen.getByLabelText('Sending account'),{target:{value:'source-owner'}});
 fireEvent.click(screen.getByRole('button',{name:'Save grant'}));
 await waitFor(()=>expect(mocks.grant).toHaveBeenCalledWith('incoming',expect.objectContaining({coordination:true,coordination_reservations:true,coordination_messages:false,source_node_id:'a'.repeat(32),source_owner:'source-owner'})));
});


it('creates an explicitly scoped native bridge grant with expiry and default-off saved SSH access', async () => {
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn().mockResolvedValue(undefined)} currentUser="owner" />);
  fireEvent.click(await screen.findByRole('button', { name: 'Add incoming grant' }));
  fireEvent.change(screen.getByLabelText('Grant name'), { target: { value: 'omni-phone' } });
  fireEvent.change(screen.getByLabelText('Grant purpose'), { target: { value: 'native-bridge' } });
  expect(screen.queryByLabelText('Allow project coordination summaries')).not.toBeInTheDocument();
  expect(screen.getByLabelText('Enable this native bridge grant')).toBeChecked();
  const saved=screen.getByLabelText('Allow saved SSH host/key selection and connection creation');
  expect(saved).not.toBeChecked();
  fireEvent.change(screen.getByLabelText('Credential', { exact: true }), { target: { value: 'owned-native-fixture-'.repeat(3) } });
  fireEvent.change(screen.getByLabelText('Expiry (ISO 8601)'), { target: { value: '2026-12-28T00:00:00.000Z' } });
  fireEvent.click(saved);
  fireEvent.click(screen.getByRole('button', { name: 'Save grant' }));
  await waitFor(()=>expect(mocks.grant).toHaveBeenCalledWith('omni-phone', expect.objectContaining({
    kind:'native-bridge',native_bridge:true,owner:'owner',saved_connections:true,expires_at:'2026-12-28T00:00:00.000Z',
    coordination:false,coordination_messages:false,coordination_reservations:false,source_node_id:'',source_owner:''
  })));
});
it('requires renewed saved SSH consent when a peer destination or credential changes', async () => {
  mocks.directory.mockResolvedValue({servers:[{...peer,saved_connections:true}],grants:[]});
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn().mockResolvedValue(undefined)} currentUser="owner" />);
  fireEvent.click(await screen.findByRole('button',{name:'Edit Builder'}));
  const saved=screen.getByLabelText('Allow saved SSH host/key selection and connection creation');
  expect(saved).toBeChecked();
  fireEvent.change(screen.getByLabelText('Server URL'),{target:{value:'https://replacement.example'}});
  expect(saved).not.toBeChecked();
  fireEvent.click(saved);expect(saved).toBeChecked();
  fireEvent.change(screen.getByLabelText('Replacement credential'),{target:{value:'replacement-fixture-'.repeat(3)}});
  expect(saved).not.toBeChecked();
});
it('keeps a native grant purpose and owner immutable while allowing revocation', async () => {
  mocks.directory.mockResolvedValue({servers:[],grants:[{id:'omni-phone',owner:'owner',kind:'native-bridge',native_bridge:true,expires_at:'2026-12-28T00:00:00.000Z',saved_connections:true,credential_ready:true,token_env:''}]});
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn().mockResolvedValue(undefined)} currentUser="owner" />);
  fireEvent.click(await screen.findByRole('button',{name:'Edit grant omni-phone'}));
  expect(screen.getByLabelText('Grant purpose')).toBeDisabled();expect(screen.getByLabelText('Session owner')).toBeDisabled();
  fireEvent.click(screen.getByLabelText('Enable this native bridge grant'));
  fireEvent.click(screen.getByRole('button',{name:'Save grant'}));
  await waitFor(()=>expect(mocks.grant).toHaveBeenCalledWith('omni-phone',expect.objectContaining({native_bridge:false,kind:'native-bridge',owner:'owner'})));
});

it.each([false, true])('retains a selected HTTPS identity until the URL is edited: %s', async changeURL => {
  const expected = 'a'.repeat(32);
  mocks.directory.mockResolvedValue({ servers: [], grants: [] });
  mocks.discovery.mockResolvedValue({ started: true, error: '', policy: { browse: true }, candidates: [
    { instance: 'selected', claimed_id: expected, host: 'selected.local', address: '192.0.2.10', port: 8443, tls: true },
  ] });
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  fireEvent.click(await screen.findByRole('button', { name: 'Configure connection to selected.local' }));
  expect(screen.getByText(expected)).toBeVisible();
  expect(mocks.save).not.toHaveBeenCalled();
  if (changeURL) fireEvent.change(screen.getByLabelText('Server URL'), { target: { value: 'https://manual.local:8443' } });
  fireEvent.change(screen.getByLabelText('Credential', { exact: true }), { target: { value: 's'.repeat(40) } });
  fireEvent.click(screen.getByRole('button', { name: 'Save server' }));
  await waitFor(() => expect(mocks.save).toHaveBeenCalledWith(expect.any(String), expect.objectContaining({ expected_node_id: changeURL ? '' : expected, url: changeURL ? 'https://manual.local:8443' : 'https://selected.local:8443' })));
});

it('preserves a saved discovery expectation when editing only its name', async () => {
  const expected = 'b'.repeat(32);
  mocks.directory.mockResolvedValue({ servers: [{ ...peer, expected_node_id: expected }], grants: [] });
  render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn()} currentUser="owner" />);
  fireEvent.click(await screen.findByRole('button', { name: 'Edit Builder' }));
  fireEvent.change(screen.getByLabelText('Name (optional)'), { target: { value: 'Renamed' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save server' }));
  await waitFor(() => expect(mocks.save).toHaveBeenCalledWith('remote', expect.objectContaining({ name: 'Renamed', expected_node_id: expected })));
});

it('keeps native session rotation explicit while changing a fleet credential', async () => {
 mocks.directory.mockResolvedValue({ servers: [{ ...peer, session_owner: 'owner', session_credential_ready: true }], grants: [] });
 render(<ServersDialog onClose={vi.fn()} onChanged={vi.fn().mockResolvedValue(undefined)} currentUser="owner" />);
 fireEvent.click(await screen.findByRole('button', {name:'Edit Builder'}));
 expect(screen.getByText(/Native session access keeps its own credential/)).toBeVisible();
 const native=screen.getByLabelText('Replacement native session credential');
 expect(native).toHaveAttribute('type','password');
 expect(native).toHaveValue('');
 fireEvent.change(screen.getByLabelText('Replacement credential',{exact:true}),{target:{value:'fleet'.repeat(8)}});
 fireEvent.click(screen.getByRole('button',{name:'Save server'}));
 await waitFor(()=>expect(mocks.save).toHaveBeenCalledWith('remote',expect.objectContaining({credential:'fleet'.repeat(8)})));
 expect(mocks.save.mock.calls[0][1]).not.toHaveProperty('session_credential');
 await screen.findByRole('button',{name:'Edit Builder'});
 fireEvent.click(screen.getByRole('button',{name:'Edit Builder'}));
 fireEvent.change(screen.getByLabelText('Replacement native session credential'),{target:{value:'native'.repeat(8)}});
 fireEvent.click(screen.getByRole('button',{name:'Save server'}));
 await waitFor(()=>expect(mocks.save).toHaveBeenLastCalledWith('remote',expect.objectContaining({session_credential:'native'.repeat(8),credential:''})));
 await waitFor(()=>expect(screen.queryByDisplayValue('native'.repeat(8))).not.toBeInTheDocument());
});
