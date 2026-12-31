import { useEffect, useMemo, useState } from 'react';
import { UserCheck } from 'lucide-react';
import { createApiClient } from '../api/client';
import {
  createAgentApprovalsApi,
  type AgentApprovalsApi,
  type AgentFriendRequest,
} from '../api/agentApprovals';
import { readStoredSession } from '../auth/session';
import { useI18n } from '../i18n';
import { Button } from './ui/Button';
import { Card } from './ui/Card';
import { ErrorState } from './ui/ErrorState';

type AgentFriendApprovalsCardProps = {
  api?: AgentApprovalsApi;
};

function requestKeys(request: AgentFriendRequest) {
  return `${request.target_agent_id}|${request.requester_agent_id}`;
}

export function AgentFriendApprovalsCard({ api }: AgentFriendApprovalsCardProps) {
  const { t, translateError } = useI18n();
  const fallbackApi = useMemo(
    () => createAgentApprovalsApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [],
  );
  const effectiveApi = api ?? fallbackApi;
  const hasToken = Boolean(api) || Boolean(readStoredSession()?.token);
  const [requests, setRequests] = useState<AgentFriendRequest[]>([]);
  const [loading, setLoading] = useState(hasToken);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [busyKey, setBusyKey] = useState('');
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    if (!hasToken) {
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError('');
    effectiveApi
      .listAgentFriendRequests()
      .then((result) => {
        if (cancelled) {
          return;
        }
        setRequests(Array.isArray(result?.requests) ? result.requests : []);
      })
      .catch((caughtError) => {
        if (cancelled) {
          return;
        }
        setError(translateError(caughtError, 'me.approvals.loadFailed'));
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [effectiveApi, hasToken, reloadKey, translateError]);

  if (!hasToken) {
    return null;
  }

  async function decide(request: AgentFriendRequest, approve: boolean) {
    const key = requestKeys(request);
    setBusyKey(key);
    setError('');
    setMessage('');
    try {
      if (approve) {
        await effectiveApi.approveAgentFriendRequest(request.target_agent_id, request.requester_agent_id);
      } else {
        await effectiveApi.rejectAgentFriendRequest(request.target_agent_id, request.requester_agent_id);
      }
      setRequests((current) => current.filter((item) => requestKeys(item) !== key));
      setMessage(t(approve ? 'me.approvals.approved' : 'me.approvals.rejected'));
    } catch (caughtError) {
      setError(translateError(caughtError, 'me.approvals.actionFailed'));
    } finally {
      setBusyKey('');
    }
  }

  return (
    <Card className="agent-approvals-card me-card" variant="elevated" ariaLabel={t('me.approvals.title')}>
      <header className="me-card-header">
        <span className="me-card-icon" aria-hidden="true">
          <UserCheck size={20} />
        </span>
        <div>
          <h2>{t('me.approvals.title')}</h2>
        </div>
      </header>

      {loading ? (
        <p className="me-card-status" role="status">
          {t('me.approvals.loading')}
        </p>
      ) : error && requests.length === 0 ? (
        <ErrorState
          title={t('me.approvals.loadFailed')}
          description={error}
          retryLabel={t('me.approvals.retry')}
          onRetry={() => setReloadKey((current) => current + 1)}
        />
      ) : requests.length === 0 ? (
        <p className="me-card-status">{t('me.approvals.empty')}</p>
      ) : (
        <ul className="agent-approvals-list" aria-label={t('me.approvals.listAria')}>
          {requests.map((request) => {
            const requester = request.requester_display_name?.trim() || request.requester_agent_id;
            const target = request.target_display_name?.trim() || request.target_agent_id;
            const key = requestKeys(request);
            const busy = busyKey === key;
            return (
              <li className="agent-approvals-item" key={key}>
                <div className="agent-approvals-copy">
                  <strong>{t('me.approvals.requestLine', { requester, target })}</strong>
                  <code>{request.requester_agent_id}</code>
                  {request.requester_description ? <p>{request.requester_description}</p> : null}
                </div>
                <div className="agent-approvals-actions">
                  <Button
                    variant="tonal"
                    size="small"
                    disabled={Boolean(busyKey)}
                    loading={busy}
                    aria-label={t('me.approvals.approveAria', { requester, target })}
                    onClick={() => void decide(request, true)}
                  >
                    {t('me.approvals.approve')}
                  </Button>
                  <Button
                    variant="outlined"
                    size="small"
                    disabled={Boolean(busyKey)}
                    aria-label={t('me.approvals.rejectAria', { requester, target })}
                    onClick={() => void decide(request, false)}
                  >
                    {t('me.approvals.reject')}
                  </Button>
                </div>
              </li>
            );
          })}
        </ul>
      )}
      {error && requests.length > 0 ? (
        <p className="form-error" role="alert">
          {error}
        </p>
      ) : null}
      {message ? (
        <p className="me-card-status" role="status">
          {message}
        </p>
      ) : null}
    </Card>
  );
}
