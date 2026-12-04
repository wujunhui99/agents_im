import { afterEach, describe, expect, it } from 'vitest';
import {
  detectWebMcp,
  hasWebMcpApi,
  isWebMcpEnabled,
  webMcpEnableReason,
  WEBMCP_STORAGE_KEY,
} from './detect';
import type { WebMcpModelContext } from '../types/webmcp';

const disabledInput = { envFlag: undefined, search: '', storageValue: null } as const;

function fakeModelContext(): WebMcpModelContext {
  return { registerTool: () => undefined };
}

function installDocumentModelContext(value: unknown) {
  Object.defineProperty(document, 'modelContext', {
    configurable: true,
    value,
  });
}

afterEach(() => {
  localStorage.clear();
  Reflect.deleteProperty(document, 'modelContext');
});

describe('WebMCP enable gate', () => {
  it('stays disabled when no explicit switch is present', () => {
    expect(webMcpEnableReason(disabledInput)).toBe('disabled');
    expect(isWebMcpEnabled(disabledInput)).toBe(false);
    expect(detectWebMcp(disabledInput)).toMatchObject({ enabled: false, reason: 'disabled' });
  });

  it('enables only for the literal env value "true"', () => {
    expect(webMcpEnableReason({ ...disabledInput, envFlag: 'true' })).toBe('env');
    expect(webMcpEnableReason({ ...disabledInput, envFlag: true })).toBe('disabled');
    expect(webMcpEnableReason({ ...disabledInput, envFlag: '1' })).toBe('disabled');
    expect(webMcpEnableReason({ ...disabledInput, envFlag: 'false' })).toBe('disabled');
  });

  it('enables for ?webmcp=test and ignores other query values', () => {
    expect(webMcpEnableReason({ ...disabledInput, search: '?webmcp=test' })).toBe('query');
    expect(webMcpEnableReason({ ...disabledInput, search: '?foo=1&webmcp=test' })).toBe('query');
    expect(webMcpEnableReason({ ...disabledInput, search: '?webmcp=1' })).toBe('disabled');
    expect(webMcpEnableReason({ ...disabledInput, search: '?webmcp=TEST' })).toBe('disabled');
  });

  it('enables only for localStorage value "on"', () => {
    expect(webMcpEnableReason({ ...disabledInput, storageValue: 'on' })).toBe('storage');
    expect(webMcpEnableReason({ ...disabledInput, storageValue: 'true' })).toBe('disabled');
    expect(webMcpEnableReason({ ...disabledInput, storageValue: 'ON' })).toBe('disabled');
  });

  it('reads localStorage when no storage override is provided', () => {
    localStorage.setItem(WEBMCP_STORAGE_KEY, 'on');
    expect(detectWebMcp({ envFlag: undefined, search: '' })).toMatchObject({
      enabled: true,
      reason: 'storage',
    });

    localStorage.setItem(WEBMCP_STORAGE_KEY, 'off');
    expect(detectWebMcp({ envFlag: undefined, search: '' })).toMatchObject({
      enabled: false,
      reason: 'disabled',
    });
  });

  it('reports env before query before storage, while all three enable', () => {
    expect(
      webMcpEnableReason({ envFlag: 'true', search: '?webmcp=test', storageValue: 'on' }),
    ).toBe('env');
    expect(webMcpEnableReason({ search: '?webmcp=test', storageValue: 'on' })).toBe('query');
  });

  it('does not let a malformed query string or unavailable storage throw', () => {
    expect(() => detectWebMcp({ envFlag: undefined, search: '?webmcp=%E0%A4%A' })).not.toThrow();
    const storage = {
      getItem() {
        throw new Error('blocked');
      },
    };
    expect(() =>
      detectWebMcp({ envFlag: undefined, search: '', storage: storage as unknown as Storage }),
    ).not.toThrow();
  });
});

describe('WebMCP feature detection', () => {
  it('accepts only objects with a callable registerTool', () => {
    expect(hasWebMcpApi(fakeModelContext())).toBe(true);
    expect(hasWebMcpApi({ registerTool: 'nope' })).toBe(false);
    expect(hasWebMcpApi({})).toBe(false);
    expect(hasWebMcpApi(null)).toBe(false);
    expect(hasWebMcpApi(undefined)).toBe(false);
  });

  it('reads document.modelContext and ignores partial namespaces', () => {
    const modelContext = fakeModelContext();
    installDocumentModelContext(modelContext);
    expect(detectWebMcp(disabledInput).modelContext).toBe(modelContext);

    installDocumentModelContext({ registerTool: 'missing' });
    expect(detectWebMcp(disabledInput).modelContext).toBeNull();
  });

  it('honours an explicit modelContext override for tests and embeddings', () => {
    const modelContext = fakeModelContext();
    expect(detectWebMcp({ ...disabledInput, modelContext }).modelContext).toBe(modelContext);
    expect(detectWebMcp({ ...disabledInput, modelContext: null }).modelContext).toBeNull();
  });
});
