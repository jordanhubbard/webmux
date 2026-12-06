import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { CredentialHubPanel } from '@frontend/components/CredentialHubPanel';
import { CoordinatorModeFixture } from './operatingModeFixture';
const mocks = vi.hoisted(() => ({ getCredentialHub: vi.fn(), credentialAIChat: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: mocks }));
beforeEach(() => {
  vi.resetAllMocks();
  mocks.getCredentialHub.mockResolvedValue({ storage_supported: true, vault: { enabled: false, secrets: [], grants: [], audit: [] }, binding: { id: 'binding', peer: 'hub', secret_id: 'key', consumer: 'ai.openai' } });
  mocks.credentialAIChat.mockResolvedValue({ reply: 'Verified reply' });
});
const panel = () => <CredentialHubPanel directory={{ servers: [], grants: [] }} currentUser="owner" />;
describe('shared credential AI major-mode boundary', () => {
  it('preserves credential management while refusing AI requests in Terminal mode', async () => {
    render(panel());
    fireEvent.click(screen.getByRole('button', { name: 'Manage shared credentials' }));
    await screen.findByRole('form', { name: 'AI assistant with shared credential' });
    expect(screen.getByRole('button', { name: 'Enable encrypted credential storage' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Ask AI with shared credential' })).toBeDisabled();
    expect(screen.getByText(/AI requests require Agent coordinator mode/)).toBeVisible();
    fireEvent.submit(screen.getByRole('form', { name: 'AI assistant with shared credential' }));
    expect(mocks.credentialAIChat).not.toHaveBeenCalled();
  });
  it('uses a configured shared credential for an explicit request in coordinator mode', async () => {
    render(panel(), { wrapper: CoordinatorModeFixture });
    fireEvent.click(screen.getByRole('button', { name: 'Manage shared credentials' }));
    await screen.findByRole('form', { name: 'AI assistant with shared credential' });
    fireEvent.change(screen.getByLabelText('AI request'), { target: { value: 'Check this connection' } });
    fireEvent.click(screen.getByRole('button', { name: 'Ask AI with shared credential' }));
    await screen.findByText('Verified reply');
    expect(mocks.credentialAIChat).toHaveBeenCalledWith('Check this connection');
  });
});
