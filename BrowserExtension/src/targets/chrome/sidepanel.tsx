import React from 'react';
import { createRoot } from 'react-dom/client';
import { PanelApp } from '../../shared/ui/PanelApp';
import { createRuntimePanelBridge } from '../../shared/ui/bridge';

const rootEl = document.getElementById('root');
if (rootEl) {
  createRoot(rootEl).render(
    <React.StrictMode>
      <PanelApp bridge={createRuntimePanelBridge()} />
    </React.StrictMode>,
  );
}
