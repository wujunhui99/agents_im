import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { CopyButton } from './CopyButton';

function renderButton() {
  return render(
    <CopyButton
      value="copy me"
      label="复制"
      copiedLabel="已复制"
      failedLabel="复制失败"
    />,
  );
}

describe('CopyButton', () => {
  it('copies the value and announces success', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });
    renderButton();

    await user.click(screen.getByRole('button', { name: '复制' }));

    expect(writeText).toHaveBeenCalledWith('copy me');
    expect(await screen.findByText('已复制')).toBeInTheDocument();
  });

  it('shows a failure state when copying is unavailable', async () => {
    const user = userEvent.setup();
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined });
    renderButton();

    await user.click(screen.getByRole('button', { name: '复制' }));

    expect(await screen.findByText('复制失败')).toBeInTheDocument();
  });
});
