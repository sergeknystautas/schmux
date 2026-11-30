import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/react';
import StatusBanner from './StatusBanner';

describe('StatusBanner', () => {
  it.each([
    ['neutral', 'banner--neutral'],
    ['warning', 'banner--warning'],
    ['error', 'banner--error'],
  ] as const)('renders the %s tone class', (tone, expected) => {
    render(<StatusBanner tone={tone} text="Message" />);
    expect(screen.getByText('Message').closest('.banner')).toHaveClass(expected);
  });

  it('carries the banner and placement classes on the root by default', () => {
    render(<StatusBanner tone="warning" text="Message" testId="root" />);
    expect(screen.getByTestId('root')).toHaveClass('banner', 'chat-status-banner');
  });

  it('omits the placement class when placement is false', () => {
    render(<StatusBanner tone="error" text="Message" testId="root" placement={false} />);
    expect(screen.getByTestId('root')).toHaveClass('banner');
    expect(screen.getByTestId('root')).not.toHaveClass('chat-status-banner');
  });

  it('appends className to the root', () => {
    render(<StatusBanner tone="neutral" text="Message" testId="root" className="extra" />);
    expect(screen.getByTestId('root')).toHaveClass('banner', 'extra');
  });

  it('renders the action wrapper only when an action is supplied', () => {
    const { rerender } = render(<StatusBanner tone="warning" text="Message" testId="root" />);
    expect(screen.getByTestId('root').querySelector('.banner__action')).toBeNull();
    rerender(
      <StatusBanner tone="warning" text="Message" testId="root" action={<button>Go</button>} />
    );
    expect(screen.getByTestId('root').querySelector('.banner__action')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Go' })).toBeInTheDocument();
  });

  it('renders the body wrapper only when a body is supplied', () => {
    const { rerender } = render(<StatusBanner tone="neutral" text="Message" testId="root" />);
    expect(screen.getByTestId('root').querySelector('.banner__body')).toBeNull();
    rerender(<StatusBanner tone="neutral" text="Message" testId="root" body={<p>Rows</p>} />);
    expect(screen.getByTestId('root').querySelector('.banner__body')).not.toBeNull();
    expect(screen.getByText('Rows')).toBeInTheDocument();
  });

  it('uses the role the caller passes and leaves the text without a live region', () => {
    render(
      <StatusBanner tone="error" role="alert" text="Message" testId="root" textTestId="text" />
    );
    expect(screen.getByTestId('root')).toHaveAttribute('role', 'alert');
    expect(screen.getByTestId('text')).not.toHaveAttribute('aria-live');
  });

  it('puts aria-live polite on the text when no role is passed', () => {
    render(
      <StatusBanner
        tone="neutral"
        text="Message"
        testId="root"
        textTestId="text"
        bodyTestId="body"
        body={<p>Rows</p>}
      />
    );
    expect(screen.getByTestId('root')).not.toHaveAttribute('role');
    expect(screen.getByTestId('text')).toHaveAttribute('aria-live', 'polite');
    expect(screen.getByTestId('body')).not.toHaveAttribute('aria-live');
    expect(screen.getByTestId('body').querySelector('[aria-live]')).toBeNull();
  });

  it('applies the aria label to the root', () => {
    render(<StatusBanner tone="neutral" text="Message" testId="root" ariaLabel="Activity" />);
    expect(screen.getByTestId('root')).toHaveAttribute('aria-label', 'Activity');
  });

  it('renders the processing marker only for the neutral tone, hidden from assistive tech', () => {
    const { rerender } = render(
      <StatusBanner tone="neutral" text="Message" testId="root" textTestId="text" />
    );
    const marker = screen.getByTestId('text').firstElementChild;
    expect(marker).toHaveClass('banner__processing');
    expect(marker).toHaveAttribute('aria-hidden', 'true');
    rerender(<StatusBanner tone="warning" text="Message" testId="root" textTestId="text" />);
    expect(screen.getByTestId('root').querySelector('.banner__processing')).toBeNull();
    rerender(<StatusBanner tone="error" text="Message" testId="root" textTestId="text" />);
    expect(screen.getByTestId('root').querySelector('.banner__processing')).toBeNull();
  });

  it('lands each slot test id on its own element', () => {
    render(
      <StatusBanner
        tone="neutral"
        text="Message"
        action={<button>Go</button>}
        body={<p>Rows</p>}
        testId="root"
        textTestId="text"
        actionTestId="action"
        bodyTestId="body"
      />
    );
    expect(screen.getByTestId('root')).toHaveClass('banner');
    expect(screen.getByTestId('text')).toHaveClass('banner__text');
    expect(screen.getByTestId('action')).toHaveClass('banner__action');
    expect(screen.getByTestId('body')).toHaveClass('banner__body');
  });
});
