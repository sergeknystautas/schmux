import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import AttachmentChips from './AttachmentChips';

describe('AttachmentChips', () => {
  it('renders an upload error as an error banner alert', () => {
    render(
      <AttachmentChips
        images={[]}
        files={[]}
        attaching={false}
        error="report.pdf: File exceeds 50 MiB"
        onRemoveImage={vi.fn()}
        onRemoveFile={vi.fn()}
        testIdPrefix="chat"
      />
    );
    const bar = screen.getByTestId('attachment-error');
    expect(bar).toHaveClass('banner', 'banner--error');
    expect(bar).not.toHaveClass('chat-status-banner');
    expect(bar).toHaveAttribute('role', 'alert');
    expect(bar).toHaveTextContent(/^report\.pdf: File exceeds 50 MiB$/);
  });

  it('renders no error banner without an error', () => {
    render(
      <AttachmentChips
        images={[]}
        files={[]}
        attaching={false}
        error={null}
        onRemoveImage={vi.fn()}
        onRemoveFile={vi.fn()}
        testIdPrefix="chat"
      />
    );
    expect(screen.queryByTestId('attachment-error')).not.toBeInTheDocument();
  });
});
