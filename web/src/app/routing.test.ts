import { describe, expect, it } from 'vitest';
import { parseRoute, routePath, tabForRoute } from './routing';

describe('app routing', () => {
  it('maps top-level destinations to URLs', () => {
    expect(parseRoute('/')).toEqual({ name: 'messages', conversationId: null });
    expect(parseRoute('/chats')).toEqual({ name: 'messages', conversationId: null });
    expect(parseRoute('/contacts')).toEqual({ name: 'contacts' });
    expect(parseRoute('/profile')).toEqual({ name: 'me' });
    expect(parseRoute('/me')).toEqual({ name: 'me' });
    expect(parseRoute('/me/credit')).toEqual({ name: 'credit' });
    expect(parseRoute('/feedback')).toEqual({ name: 'feedback' });
    expect(parseRoute('/workspaces')).toEqual({ name: 'organizations' });
  });

  it('round-trips an encoded conversation id', () => {
    const route = parseRoute('/chats/single%3A1001%3A2002');
    expect(route).toEqual({ name: 'messages', conversationId: 'single:1001:2002' });
    expect(routePath(route)).toBe('/chats/single%3A1001%3A2002');
  });

  it('tolerates trailing slashes and retires Discover/Moments to the messages tab', () => {
    expect(parseRoute('/messages/')).toEqual({ name: 'messages', conversationId: null });
    // Production has no Moments page; the retired paths must not render a dead
    // route or a 404 screen.
    expect(parseRoute('/moments')).toEqual({ name: 'messages', conversationId: null });
    expect(parseRoute('/discover/moments')).toEqual({ name: 'messages', conversationId: null });
    expect(parseRoute('/discover')).toEqual({ name: 'messages', conversationId: null });
  });

  it('reports which primary tab owns a route', () => {
    expect(tabForRoute({ name: 'messages', conversationId: null })).toBe('messages');
    expect(tabForRoute({ name: 'contacts' })).toBe('contacts');
    expect(tabForRoute({ name: 'me' })).toBe('me');
    expect(tabForRoute({ name: 'organizations' })).toBeNull();
  });

  it('builds the conversation path with encoding', () => {
    expect(routePath({ name: 'messages', conversationId: 'group:grp_1' })).toBe(
      '/chats/group%3Agrp_1',
    );
    expect(routePath({ name: 'messages' })).toBe('/chats');
  });
});
