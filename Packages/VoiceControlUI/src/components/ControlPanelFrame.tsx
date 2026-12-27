import type { ReactNode } from 'react';
import { BROWSER_PANEL_CSS } from '../browser-panel-styles';
import { VOICE_CONTROL_UI_CSS } from '../styles';

interface ControlPanelFrameProps {
  host: 'browser' | 'hud';
  mode?: 'drawer' | 'compact';
  fill?: boolean;
  testId?: string;
  children: ReactNode;
}

export function ControlPanelFrame({
  host,
  mode = 'drawer',
  fill = false,
  testId,
  children,
}: ControlPanelFrameProps) {
  const browser = host === 'browser';
  const prefix = browser ? 'vi' : 'vcu';
  return (
    <div
      className={`${prefix}-root`}
      style={fill ? { height: '100%', width: '100%' } : undefined}
      data-testid={testId}
    >
      <style>{browser ? BROWSER_PANEL_CSS : VOICE_CONTROL_UI_CSS}</style>
      {mode === 'drawer' ? <div className={`${prefix}-shell`}>{children}</div> : children}
    </div>
  );
}
