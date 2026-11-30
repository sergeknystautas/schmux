import React from 'react';

type StatusBannerTone = 'neutral' | 'warning' | 'error';

export interface StatusBannerProps {
  tone: StatusBannerTone;
  role?: 'alert' | 'status' | 'region';
  text: React.ReactNode;
  action?: React.ReactNode;
  body?: React.ReactNode;
  className?: string;
  testId?: string;
  textTestId?: string;
  actionTestId?: string;
  bodyTestId?: string;
  ariaLabel?: string;
  /** Apply the chat placement class. Defaults to true; the composer's
   *  attachment error passes false. */
  placement?: boolean;
}

export default function StatusBanner({
  tone,
  role,
  text,
  action,
  body,
  className,
  testId,
  textTestId,
  actionTestId,
  bodyTestId,
  ariaLabel,
  placement = true,
}: StatusBannerProps) {
  const classes = ['banner', `banner--${tone}`];
  if (placement) classes.push('chat-status-banner');
  if (className) classes.push(className);

  return (
    <div className={classes.join(' ')} role={role} aria-label={ariaLabel} data-testid={testId}>
      {/* A bar with no root role has no other announcement mechanism; a bar with a role announces through it. */}
      <div className="banner__row">
        <span
          className="banner__text"
          aria-live={role === 'alert' || role === 'status' ? undefined : 'polite'}
          data-testid={textTestId}
        >
          {tone === 'neutral' ? <span className="banner__processing" aria-hidden="true" /> : null}
          {text}
        </span>
        {action ? (
          <div className="banner__action" data-testid={actionTestId}>
            {action}
          </div>
        ) : null}
      </div>
      {body ? (
        <div className="banner__body" data-testid={bodyTestId}>
          {body}
        </div>
      ) : null}
    </div>
  );
}
