import type { ControlStepItem } from '../types';

const STEP_SYMBOL = {
  running: '⋯',
  done: '✓',
  warning: '!',
  error: '×',
} satisfies Record<ControlStepItem['status'], string>;

export function ControlStepList({
  steps,
  host,
}: {
  steps: readonly ControlStepItem[];
  host: 'browser' | 'hud';
}) {
  if (!steps.length) return null;
  const browser = host === 'browser';
  return (
    <ul className={browser ? 'vi-step-list' : 'vcu-steps'}>
      {steps.map((step) => (
        <li key={step.id} className={browser ? 'vi-step-item' : 'vcu-step'}>
          <span className={browser ? `vi-step-icon ${step.status}` : undefined}>
            {STEP_SYMBOL[step.status]}
          </span>
          <div>
            <div>{step.title}</div>
            {step.detail && <div className="vcu-step-detail">{step.detail}</div>}
          </div>
        </li>
      ))}
    </ul>
  );
}
