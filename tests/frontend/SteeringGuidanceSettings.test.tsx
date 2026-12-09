import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SteeringGuidanceSettings } from '@frontend/components/SteeringGuidanceSettings';
import { CoordinatorModeFixture } from './operatingModeFixture';
const mock = vi.hoisted(() => ({ getEvaluatorGuidance: vi.fn(), updateEvaluatorGuidance: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: mock }));
const original = { content: '# Existing skills', revision: 'g1', path: 'config/AGENTS.md', default_content: '# Starter skills' };
beforeEach(() => { vi.resetAllMocks(); mock.getEvaluatorGuidance.mockResolvedValue(original); });
it('loads and saves Markdown with the current revision', async () => {
 mock.updateEvaluatorGuidance.mockResolvedValue({ ...original, content: '# New skills', revision: 'g2' });
 render(<SteeringGuidanceSettings />, { wrapper: CoordinatorModeFixture });
 const editor = await screen.findByLabelText('Steering instructions'); expect(editor).toHaveValue(original.content);
 fireEvent.change(editor, { target: { value: '# New skills' } });
 fireEvent.click(screen.getByRole('button', { name: 'Save steering skills' }));
 await waitFor(() => expect(mock.updateEvaluatorGuidance).toHaveBeenCalledWith({ content: '# New skills', revision: 'g1' }));
 await screen.findByRole('status'); expect(screen.getByRole('button', { name: 'Save steering skills' })).toBeDisabled();
});
it('preserves an unsaved draft after a conflicting API edit and permits explicit reload', async () => {
 mock.updateEvaluatorGuidance.mockRejectedValue(new Error('Steering guidance changed; reload before saving'));
 render(<SteeringGuidanceSettings />, { wrapper: CoordinatorModeFixture }); const editor = await screen.findByLabelText('Steering instructions');
 fireEvent.change(editor, { target: { value: '# My draft' } }); fireEvent.click(screen.getByRole('button', { name: 'Save steering skills' }));
 await screen.findByRole('alert'); expect(editor).toHaveValue('# My draft');
 mock.getEvaluatorGuidance.mockResolvedValue({ ...original, content: '# Remote edit', revision: 'g2' });
 fireEvent.click(screen.getByRole('button', { name: 'Reload saved skills' })); await waitFor(() => expect(editor).toHaveValue('# Remote edit'));
});
it('loads starter skills as an unsaved edit without calling the API', async () => {
 render(<SteeringGuidanceSettings />, { wrapper: CoordinatorModeFixture }); const editor = await screen.findByLabelText('Steering instructions');
 fireEvent.click(screen.getByRole('button', { name: 'Use starter skills' })); expect(editor).toHaveValue('# Starter skills');
 expect(mock.updateEvaluatorGuidance).not.toHaveBeenCalled();
});
