import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { api, type OperatingMode } from '../utils/api';

type ModeState = {
  value: OperatingMode | null;
  error: string;
  coordinator: boolean;
  refresh: () => Promise<void>;
  setMode: (mode: 'terminal' | 'coordinator') => Promise<void>;
};
export const OperatingModeContext = createContext<ModeState>({
  value: null, error: '', coordinator: false, refresh: async () => {}, setMode: async () => {},
});
export function useOperatingMode() { return useContext(OperatingModeContext); }

export function OperatingModeProvider({ children }: { children: ReactNode }) {
  const [value, setValue] = useState<OperatingMode | null>(null);
  const [error, setError] = useState('');
  const generation = useRef(0);
  const refresh = useCallback(async () => {
    const version = ++generation.current;
    try {
      const current = await api.getOperatingMode();
      if (version === generation.current) { setValue(current); setError(''); }
    } catch {
      if (version === generation.current) {
        setValue(null);
        setError('Operating mode could not be verified. Core terminal services remain available.');
      }
    }
  }, []);
  useEffect(() => {
    let closed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function watch() {
      await refresh();
      if (!closed) timer = setTimeout(() => { void watch(); }, 10000);
    }
    void watch();
    return () => { closed = true; clearTimeout(timer); generation.current++; };
  }, [refresh]);
  const setMode = useCallback(async (mode: 'terminal' | 'coordinator') => {
    generation.current++;
    const saved = await api.setOperatingMode(mode, value?.revision);
    generation.current++;
    setValue(saved);
    setError('');
  }, [value?.revision]);

  return <OperatingModeContext.Provider value={{ value, error, coordinator: value?.mode === 'coordinator', refresh, setMode }}>
    {children}
  </OperatingModeContext.Provider>;
}
