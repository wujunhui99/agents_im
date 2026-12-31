import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { RouterProvider } from '../router';
import { EMPTY_AGENT_COPY, EmptyAgentState } from './EmptyAgentState';

function renderEmpty(onRefresh = vi.fn(), refreshing = false) {
  return render(
    <RouterProvider>
      <EmptyAgentState onRefresh={onRefresh} refreshing={refreshing} />
    </RouterProvider>,
  );
}

describe('EmptyAgentState', () => {
  it('mentions both MCP servers and links to the integrations page', () => {
    renderEmpty();

    const copy = screen.getByText(EMPTY_AGENT_COPY);
    expect(copy).toHaveTextContent('Agents IM MCP');
    expect(copy).toHaveTextContent('Agent Mail MCP');
    expect(screen.getByRole('link', { name: /查看接入方式/ })).toHaveAttribute(
      'href',
      '/integrations',
    );
  });

  it('keeps the refresh behavior', async () => {
    const user = userEvent.setup();
    const onRefresh = vi.fn();
    renderEmpty(onRefresh);

    await user.click(screen.getByRole('button', { name: '刷新' }));
    expect(onRefresh).toHaveBeenCalledTimes(1);
  });

  it('disables refresh while refreshing', () => {
    renderEmpty(vi.fn(), true);

    expect(screen.getByRole('button', { name: '正在刷新…' })).toBeDisabled();
  });
});
