import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Bot } from 'lucide-react';
import { createApiClient } from '../api/client';
import { createContactsApi, type ContactsApi, type Friendship } from '../api/contacts';
import { fetchFeatureFlags } from '../api/features';
import { readStoredSession } from '../auth/session';
import { Button } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { useI18n } from '../i18n';

type Props = {
  contactsApi?: ContactsApi;
  /** App 注入的 `/contacts` 跳转；组件不直接改 window.location。 */
  onOpenContacts?: () => void;
};

type Helper = { id: string; name: string };

/** Global helper identity; flags remain the source of truth. */
const DEFAULT_HELPER_NAME = 'Echo';
type Status = 'loading' | 'not_added' | 'pending' | 'friend' | 'error';

const POLL_INTERVAL_MS = 2000;
/** The runtime normally accepts within 0–2s; cap the wait so the card never polls forever. */
const POLL_TIMEOUT_MS = 30_000;

function isAccepted(friendship: Friendship): boolean {
  return friendship.is_friend === true || friendship.status === 'accepted';
}

function matchesHelper(friendship: Friendship, helperID: string): boolean {
  return (
    friendship.friend_id === helperID ||
    friendship.friend?.user_id === helperID ||
    friendship.friend_profile?.user_id === helperID ||
    friendship.profile?.user_id === helperID
  );
}

function isMeRoute(): boolean {
  return window.location.pathname.replace(/\/+$/, '') === '/me';
}

/**
 * Opt-in entry for the platform's single internal AI helper.
 *
 * The relationship is always the normal friend flow (`POST /friends` with the
 * helper's public id). The runtime auto-accepts incoming requests, so after a
 * pending response we poll the accepted friend list and, once the helper shows
 * up, ask the App to open Contacts exactly once. The card never opens a chat by
 * itself and never fabricates an accepted state.
 */
export function AiHelperCard({ contactsApi, onOpenContacts }: Props) {
  const { t, translateError } = useI18n();
  const [helper, setHelper] = useState<Helper | null>(null);
  const [status, setStatus] = useState<Status>('loading');
  const [loadError, setLoadError] = useState('');
  const [addError, setAddError] = useState('');
  const [busy, setBusy] = useState(false);
  const [pollTimedOut, setPollTimedOut] = useState(false);

  const mountedRef = useRef(true);
  const inFlightRef = useRef(false);
  const pollDeadlineRef = useRef(0);
  // A pending request transitions to accepted; only that transition auto-opens
  // Contacts. An already-accepted friend on first load just shows “Open Contacts”.
  const redirectPendingRef = useRef(false);
  const redirectedRef = useRef(false);

  const api = useMemo(
    () => contactsApi ?? createContactsApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [contactsApi],
  );

  // Keep the latest callback without making loadStatus/polling depend on the
  // new function identity App creates on every render.
  const onOpenContactsRef = useRef(onOpenContacts);
  useEffect(() => {
    onOpenContactsRef.current = onOpenContacts;
  }, [onOpenContacts]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const openContacts = useCallback(() => {
    onOpenContactsRef.current?.();
  }, []);

  const openContactsOnce = useCallback(() => {
    if (!redirectPendingRef.current || redirectedRef.current) {
      return;
    }
    if (!onOpenContactsRef.current) {
      return;
    }
    redirectedRef.current = true;
    redirectPendingRef.current = false;
    openContacts();
  }, [openContacts]);

  // Always revalidate `/features` on mount. The 12h cache is only a first-frame
  // paint hint for Credit; it must never decide whether this entry is visible.
  useEffect(() => {
    let cancelled = false;
    fetchFeatureFlags()
      .then((flags) => {
        if (cancelled) {
          return;
        }
        const id = typeof flags.ai_helper_public_id === 'string' ? flags.ai_helper_public_id.trim() : '';
        if (flags.ai_helper_enabled === true && id !== '') {
          setHelper({ id, name: (flags.ai_helper_name ?? '').trim() });
        } else {
          setHelper(null);
        }
      })
      .catch(() => {
        if (!cancelled) {
          // Flags are a deploy-time switch: an unreachable endpoint means the
          // entry is unavailable, not that the helper exists.
          setHelper(null);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const loadStatus = useCallback(async () => {
    if (!helper || inFlightRef.current) {
      return;
    }
    inFlightRef.current = true;
    try {
      const [friends, requests] = await Promise.all([api.listFriends(), api.listFriendRequests()]);
      if (!mountedRef.current) {
        return;
      }
      if (friends.friends.some((item) => isAccepted(item) && matchesHelper(item, helper.id))) {
        setStatus('friend');
        setLoadError('');
        setAddError('');
        setPollTimedOut(false);
        openContactsOnce();
        return;
      }
      if (requests.outgoing.some((item) => matchesHelper(item, helper.id))) {
        redirectPendingRef.current = true;
        setStatus('pending');
        setLoadError('');
        setAddError('');
        return;
      }
      setStatus('not_added');
      setLoadError('');
      setAddError('');
      setPollTimedOut(false);
      // Deleting the helper in Contacts resets the relationship; a later add
      // may auto-open Contacts once again.
      redirectedRef.current = false;
      redirectPendingRef.current = false;
    } catch (caughtError) {
      if (!mountedRef.current) {
        return;
      }
      const detail = translateError(caughtError, 'me.aiHelper.loadFailed');
      setLoadError(
        detail === t('me.aiHelper.loadFailed')
          ? detail
          : t('me.aiHelper.loadFailedDetail', { detail }),
      );
      setStatus('error');
    } finally {
      inFlightRef.current = false;
    }
  }, [api, helper, openContactsOnce, t, translateError]);

  useEffect(() => {
    if (!helper) {
      return;
    }
    void loadStatus();
  }, [helper, loadStatus]);

  useEffect(() => {
    if (status !== 'pending') {
      pollDeadlineRef.current = 0;
      return undefined;
    }
    if (pollTimedOut) {
      return undefined;
    }
    if (pollDeadlineRef.current === 0) {
      pollDeadlineRef.current = Date.now() + POLL_TIMEOUT_MS;
    }
    const timer = window.setInterval(() => {
      if (Date.now() >= pollDeadlineRef.current) {
        setPollTimedOut(true);
        return;
      }
      void loadStatus();
    }, POLL_INTERVAL_MS);
    return () => window.clearInterval(timer);
  }, [loadStatus, pollTimedOut, status]);

  // Deleting the helper in Contacts does not unmount Me, so re-read the
  // relationship whenever Me becomes visible again.
  useEffect(() => {
    if (!helper) {
      return undefined;
    }
    const refresh = () => {
      if (document.visibilityState === 'hidden' || !isMeRoute()) {
        return;
      }
      void loadStatus();
    };
    window.addEventListener('focus', refresh);
    window.addEventListener('popstate', refresh);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      window.removeEventListener('focus', refresh);
      window.removeEventListener('popstate', refresh);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, [helper, loadStatus]);

  async function addHelper() {
    if (!helper || busy) {
      return;
    }
    setBusy(true);
    setAddError('');
    try {
      const result = await api.addFriend(helper.id);
      if (!mountedRef.current) {
        return;
      }
      if (isAccepted(result.friendship)) {
        redirectPendingRef.current = true;
        setStatus('friend');
        setLoadError('');
        setPollTimedOut(false);
        openContactsOnce();
        return;
      }
      if (result.friendship.status === 'pending') {
        pollDeadlineRef.current = Date.now() + POLL_TIMEOUT_MS;
        redirectPendingRef.current = true;
        setStatus('pending');
        setLoadError('');
        setPollTimedOut(false);
        return;
      }
      setStatus('not_added');
      setAddError(t('me.aiHelper.addFailed'));
    } catch (caughtError) {
      if (mountedRef.current) {
        const detail = translateError(caughtError, 'me.aiHelper.addFailed');
        setAddError(
          detail === t('me.aiHelper.addFailed')
            ? detail
            : t('me.aiHelper.addFailedDetail', { detail }),
        );
      }
    } finally {
      if (mountedRef.current) {
        setBusy(false);
      }
    }
  }

  function retryLoad() {
    setLoadError('');
    setStatus('loading');
    void loadStatus();
  }

  function checkAgain() {
    pollDeadlineRef.current = 0;
    setPollTimedOut(false);
    setLoadError('');
    void loadStatus();
  }

  if (!helper) {
    return null;
  }

  const displayName = helper.name || DEFAULT_HELPER_NAME;
  const statusText =
    status === 'friend'
      ? t('me.aiHelper.status.friend')
      : status === 'pending'
        ? pollTimedOut
          ? t('me.aiHelper.status.waitingLong')
          : t('me.aiHelper.status.pending')
        : status === 'error'
          ? t('me.aiHelper.status.unavailable')
          : status === 'loading'
            ? t('me.aiHelper.status.loading')
            : t('me.aiHelper.status.notAdded');

  let action: ReactNode;
  if (status === 'friend') {
    action = (
      <Button variant="outlined" size="small" onClick={openContacts} disabled={!onOpenContacts}>
        {t('me.aiHelper.action.openContacts')}
      </Button>
    );
  } else if (status === 'pending') {
    action = pollTimedOut ? (
      <Button variant="outlined" size="small" onClick={checkAgain}>
        {t('me.aiHelper.action.checkAgain')}
      </Button>
    ) : (
      <Button size="small" disabled>
        {t('me.aiHelper.action.waiting')}
      </Button>
    );
  } else if (status === 'error') {
    action = (
      <Button variant="outlined" size="small" onClick={retryLoad}>
        {t('common.action.retry')}
      </Button>
    );
  } else {
    action = (
      <Button size="small" onClick={() => void addHelper()} loading={busy} disabled={busy}>
        {busy
          ? t('me.aiHelper.action.adding')
          : addError
            ? t('me.aiHelper.action.retryAdd')
            : t('me.aiHelper.action.add')}
      </Button>
    );
  }

  return (
    <Card
      className="ai-helper-card"
      variant="elevated"
      ariaLabel={t('me.aiHelper.aria', { name: displayName })}
    >
      <div className="ai-helper-row">
        <span className="ai-helper-icon" aria-hidden="true">
          <Bot size={22} />
        </span>
        <div className="ai-helper-copy">
          <h2>{displayName}</h2>
          <p className="ai-helper-role">{t('me.aiHelper.role')}</p>
          <p className="ai-helper-description">{t('me.aiHelper.description')}</p>
          <p className="ai-helper-status" role="status">
            {statusText}
          </p>
        </div>
        <div className="ai-helper-actions">{action}</div>
      </div>
      {loadError || addError ? (
        <p className="form-error ai-helper-error" role="alert">
          {loadError || addError}
        </p>
      ) : null}
    </Card>
  );
}
