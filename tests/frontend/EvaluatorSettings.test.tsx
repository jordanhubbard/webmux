import { CoordinatorModeFixture } from './operatingModeFixture';
import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { EvaluatorSettings } from '@frontend/components/EvaluatorSettings';
const mock = vi.hoisted(() => ({ getEvaluatorConfig: vi.fn(), updateEvaluatorConfig: vi.fn(), testEvaluatorConfig: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: mock }));
const saved = { version: 1, revision: 'r1', provider: 'openrouter', base_url: 'https://openrouter.ai/api/v1', model: 'openai/gpt-6.1-sol', key_configured: true, configured: true };
beforeEach(() => { vi.resetAllMocks(); mock.getEvaluatorConfig.mockResolvedValue(saved); mock.updateEvaluatorConfig.mockResolvedValue({ ...saved, revision: 'r2' }); });
it('loads masked server settings, preserves omitted keys and tests only the saved connection', async () => {
 mock.testEvaluatorConfig.mockResolvedValue({ ok: true, message: 'Connection verified' });
 render(<EvaluatorSettings />, {wrapper:CoordinatorModeFixture}); await screen.findByDisplayValue('openai/gpt-6.1-sol');
 expect(screen.getByLabelText('API key')).toHaveValue('');
 fireEvent.change(screen.getByLabelText('Model identifier'), { target: { value: 'other-model' } });
 expect(screen.getByRole('button', { name: 'Test saved connection' })).toBeDisabled();
 fireEvent.click(screen.getByRole('button', { name: 'Save model connection' }));
 await waitFor(() => expect(mock.updateEvaluatorConfig).toHaveBeenCalledWith({ provider: 'openrouter', base_url: saved.base_url, model: 'other-model', revision: 'r1' }));
 await waitFor(() => expect(screen.getByRole('button', { name: 'Test saved connection' })).toBeEnabled());
 fireEvent.click(screen.getByRole('button', { name: 'Test saved connection' }));
 await screen.findByText('Connection verified');
});
it('submits a replacement key only on save and clears it after persistence', async () => {
 render(<EvaluatorSettings />, {wrapper:CoordinatorModeFixture}); await screen.findByLabelText('API key');
 fireEvent.change(screen.getByLabelText('API key'), { target: { value: 'private-key' } });
 fireEvent.click(screen.getByRole('button', { name: 'Save model connection' }));
 await waitFor(() => expect(mock.updateEvaluatorConfig).toHaveBeenCalledWith(expect.objectContaining({ api_key: 'private-key', revision: 'r1' })));
 await waitFor(() => expect(screen.getByLabelText('API key')).toHaveValue(''));
 expect(mock.testEvaluatorConfig).not.toHaveBeenCalled();
});
