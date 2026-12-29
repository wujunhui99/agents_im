import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import {
  isAuthFailureError,
  type ApiError,
  type MailAgent,
  type Mailbox,
  type MailQuota,
} from '../api';
import { asApiError } from '../utils/errors';
import { useAuth } from './AuthContext';

type MailDataState = {
  loading: boolean;
  refreshing: boolean;
  error: ApiError | null;
  agents: MailAgent[];
  agent: MailAgent | null;
  mailboxes: Mailbox[];
  quota: MailQuota | null;
};

type MailDataValue = MailDataState & {
  refresh: () => Promise<void>;
  refreshSummary: () => Promise<void>;
  applyClaim: (mailbox: Mailbox, quota: MailQuota) => void;
};

const initialState: MailDataState = {
  loading: true,
  refreshing: false,
  error: null,
  agents: [],
  agent: null,
  mailboxes: [],
  quota: null,
};

const MailDataContext = createContext<MailDataValue | null>(null);

export function useMailData(): MailDataValue {
  const value = useContext(MailDataContext);
  if (!value) {
    throw new Error('useMailData must be used inside MailDataProvider');
  }
  return value;
}

export function MailDataProvider({ children }: { children: ReactNode }) {
  const { session, api } = useAuth();
  const token = session?.token ?? null;
  const [state, setState] = useState<MailDataState>(initialState);
  const stateRef = useRef(state);
  stateRef.current = state;
  const requestId = useRef(0);

  const load = useCallback(
    async (initial: boolean) => {
      if (!token) {
        return;
      }
      const id = ++requestId.current;
      setState((prev) =>
        initial
          ? { ...prev, loading: true, error: null }
          : { ...prev, refreshing: true, error: null },
      );
      try {
        const result = await api.mail.listAgents();
        if (id !== requestId.current) {
          return;
        }
        const agents = result.agents ?? [];
        const first = agents[0] ?? null;
        if (!first) {
          setState({
            loading: false,
            refreshing: false,
            error: null,
            agents: [],
            agent: null,
            mailboxes: [],
            quota: null,
          });
          return;
        }
        const summary = await api.mail.getSummary(first.agent_id);
        if (id !== requestId.current) {
          return;
        }
        setState({
          loading: false,
          refreshing: false,
          error: null,
          agents,
          agent: first,
          mailboxes: summary.mailboxes ?? [],
          quota: summary.quota ?? null,
        });
      } catch (error) {
        if (id !== requestId.current) {
          return;
        }
        if (isAuthFailureError(error)) {
          setState((prev) => ({ ...prev, loading: false, refreshing: false }));
          return;
        }
        setState((prev) => ({
          ...prev,
          loading: false,
          refreshing: false,
          error: asApiError(error),
        }));
      }
    },
    [api, token],
  );

  useEffect(() => {
    if (!token) {
      requestId.current += 1;
      setState({ ...initialState, loading: false });
      return;
    }
    void load(true);
  }, [token, load]);

  const refresh = useCallback(async () => {
    await load(false);
  }, [load]);

  // Used after a successful purchase: only the summary needs to be re-read.
  // When no agent is paired yet we fall back to a full reload so a newly
  // paired agent appears without a manual page refresh.
  const refreshSummary = useCallback(async () => {
    if (!token) {
      return;
    }
    const current = stateRef.current.agent;
    if (!current) {
      await load(false);
      return;
    }
    const id = ++requestId.current;
    try {
      const summary = await api.mail.getSummary(current.agent_id);
      if (id !== requestId.current) {
        return;
      }
      setState((prev) =>
        prev.agent?.agent_id === current.agent_id
          ? {
              ...prev,
              mailboxes: summary.mailboxes ?? prev.mailboxes,
              quota: summary.quota ?? prev.quota,
              error: null,
            }
          : prev,
      );
    } catch (error) {
      if (id !== requestId.current) {
        return;
      }
      if (!isAuthFailureError(error)) {
        setState((prev) => ({ ...prev, error: asApiError(error) }));
      }
    }
  }, [api, load, token]);

  const applyClaim = useCallback((mailbox: Mailbox, quota: MailQuota) => {
    setState((prev) => ({
      ...prev,
      quota,
      mailboxes: prev.mailboxes.some((item) => item.id === mailbox.id)
        ? prev.mailboxes
        : [...prev.mailboxes, mailbox],
    }));
  }, []);

  const value = useMemo<MailDataValue>(
    () => ({ ...state, refresh, refreshSummary, applyClaim }),
    [state, refresh, refreshSummary, applyClaim],
  );

  return <MailDataContext.Provider value={value}>{children}</MailDataContext.Provider>;
}
