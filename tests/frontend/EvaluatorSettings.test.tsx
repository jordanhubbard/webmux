import { CoordinatorModeFixture } from './operatingModeFixture';
import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { EvaluatorSettings } from '@frontend/components/EvaluatorSettings';
const mock = vi.hoisted(() => ({ getEvaluatorConfig: vi.fn(), updateEvaluatorConfig: vi.fn(), testEvaluatorConfig: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: mock }));
const saved = { model_calls_per_hour: 6, version: 1, revision: 'r1', provider: 'openrouter', base_url: 'https://openrouter.ai/api/v1', model: 'openai/gpt-6.1-sol', key_configured: true, configured: true };
beforeEach(() => { vi.resetAllMocks(); mock.getEvaluatorConfig.mockResolvedValue(saved); mock.updateEvaluatorConfig.mockResolvedValue({ ...saved, revision: 'r2' }); });
it('loads masked server settings, preserves omitted keys and tests only the saved connection', async () => {
 mock.testEvaluatorConfig.mockResolvedValue({ ok: true, message: 'Connection verified' });
 render(<EvaluatorSettings />, {wrapper:CoordinatorModeFixture}); await screen.findByDisplayValue('openai/gpt-6.1-sol');
 expect(screen.getByLabelText('API key')).toHaveValue('');
 fireEvent.change(screen.getByLabelText('Model identifier'), { target: { value: 'other-model' } });
 expect(screen.getByRole('button', { name: 'Test saved connection' })).toBeDisabled();
 fireEvent.click(screen.getByRole('button', { name: 'Save model connection' }));
 await waitFor(() => expect(mock.updateEvaluatorConfig).toHaveBeenCalledWith({ provider: 'openrouter', base_url: saved.base_url, model: 'other-model', revision: 'r1', model_calls_per_hour: 6, resume_paused_goals: false }));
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

it('shows the saved reviewer limit, validates it and saves policy without sending the stored key', async () => {
 mock.getEvaluatorConfig.mockResolvedValue({ ...saved, model_calls_per_hour: 12 });
 mock.updateEvaluatorConfig.mockResolvedValue({ ...saved, revision: 'r2', model_calls_per_hour: 24 });
 render(<EvaluatorSettings />, { wrapper: CoordinatorModeFixture });
 const limit = await screen.findByLabelText('Model calls per hour (per account)');
 expect(limit).toHaveValue(12);
 fireEvent.change(limit, { target: { value: '0' } });
 expect(screen.getByRole('button', { name: 'Save model connection' })).toBeDisabled();
 fireEvent.change(limit, { target: { value: '24' } });
 fireEvent.click(screen.getByRole('button', { name: 'Save model connection' }));
 await waitFor(() => expect(mock.updateEvaluatorConfig).toHaveBeenCalledWith({ provider: saved.provider, base_url: saved.base_url, model: saved.model, revision: saved.revision, model_calls_per_hour: 24, resume_paused_goals: false }));
 await waitFor(() => expect(limit).toHaveValue(24));
 expect(mock.testEvaluatorConfig).not.toHaveBeenCalled();
});

it('persists explicit paused-goal authorization without sending the stored key', async () => {
 mock.updateEvaluatorConfig.mockResolvedValue({...saved,resume_paused_goals:true});
 render(<EvaluatorSettings />, {wrapper:CoordinatorModeFixture});
 const toggle=await screen.findByLabelText('Automatically resume paused Codex goals');
 expect(toggle).not.toBeChecked();fireEvent.click(toggle);
 fireEvent.click(screen.getByRole('button',{name:'Save model connection'}));
 await waitFor(()=>expect(mock.updateEvaluatorConfig).toHaveBeenCalledWith(expect.objectContaining({resume_paused_goals:true})));
 expect(mock.updateEvaluatorConfig.mock.calls[0][0]).not.toHaveProperty('api_key');
 await waitFor(()=>expect(toggle).toBeChecked());
});
