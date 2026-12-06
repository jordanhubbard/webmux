import type { ReactNode } from 'react';
import { OperatingModeContext } from '@frontend/contexts/OperatingModeContext';
export function CoordinatorModeFixture({ children }: { children: ReactNode }) {
 return <OperatingModeContext.Provider value={{ value: { contract: 'webmux-operation-mode/v1', mode: 'coordinator', revision: 'fixture', terminal_services: true, model_required: true, model_connection: 'configured' }, error: '', coordinator: true, refresh: async () => {}, setMode: async () => {} }}>{children}</OperatingModeContext.Provider>;
}
