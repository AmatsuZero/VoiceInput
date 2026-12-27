import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

export default defineConfig({
  plugins: [react()],
  base: './',
  define: { 'process.env.NODE_ENV': JSON.stringify('production') },
  build: {
    outDir: 'dist/hud',
    emptyOutDir: true,
    sourcemap: false,
    cssCodeSplit: false,
    lib: {
      // WKWebView loads the packaged HUD from file://, where module scripts require CORS.
      entry: 'src/hud-entry.tsx',
      name: 'VoiceControlHUD',
      formats: ['iife'],
      fileName: () => 'voice-control-hud.js',
    },
  },
});
