import type React from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';

interface VoiceComposerProps {
  voice: {
    active: boolean;
    partialText: string;
    finalText: string | null;
    finalSeq: number;
    lastError: string | null;
  };
  voiceAvailable: boolean;
  voiceAutoSendMode: 'countdown_2s' | 'manual';
  disabled: boolean;
  isTaskActive: boolean;
  onStartVoice: () => void;
  onStopVoice: () => void;
  onSubmitPrompt: (prompt: string) => void;
  onCancelTask: () => void;
  quickPrompts: readonly string[];
  listeningPrompt: string;
  placeholder: string;
}

const COUNTDOWN_TOTAL_MS = 2000;

export const VoiceComposer: React.FC<VoiceComposerProps> = ({
  voice,
  voiceAvailable,
  voiceAutoSendMode,
  disabled,
  isTaskActive,
  onStartVoice,
  onStopVoice,
  onSubmitPrompt,
  onCancelTask,
  quickPrompts,
  listeningPrompt,
  placeholder,
}) => {
  const [text, setText] = useState('');
  const [countdownMs, setCountdownMs] = useState<number | null>(null);
  const lastHandledFinalSeq = useRef(voice.finalSeq);
  const timerRef = useRef<number | null>(null);

  const submitPrompt = useRef(onSubmitPrompt);
  useEffect(() => {
    submitPrompt.current = onSubmitPrompt;
  }, [onSubmitPrompt]);

  const clearCountdown = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearInterval(timerRef.current);
      timerRef.current = null;
    }
    setCountdownMs(null);
  }, []);

  useEffect(() => {
    if (disabled || isTaskActive || voiceAutoSendMode !== 'countdown_2s') clearCountdown();
    if (voice.finalSeq > lastHandledFinalSeq.current && voice.finalText) {
      lastHandledFinalSeq.current = voice.finalSeq;
      const transcript = voice.finalText.trim();
      setText(transcript);

      if (transcript && voiceAutoSendMode === 'countdown_2s' && !disabled && !isTaskActive) {
        clearCountdown();
        let remaining = COUNTDOWN_TOTAL_MS;
        setCountdownMs(remaining);
        timerRef.current = window.setInterval(() => {
          remaining -= 100;
          if (remaining <= 0) {
            clearCountdown();
            submitPrompt.current(transcript);
            setText('');
          } else {
            setCountdownMs(remaining);
          }
        }, 100);
      }
    }
  }, [voice.finalSeq, voice.finalText, voiceAutoSendMode, disabled, isTaskActive, clearCountdown]);

  useEffect(
    () => () => {
      if (timerRef.current !== null) window.clearInterval(timerRef.current);
    },
    [],
  );

  const handleManualSend = () => {
    const trimmed = text.trim();
    if (!trimmed || disabled || isTaskActive) return;
    clearCountdown();
    onSubmitPrompt(trimmed);
    setText('');
  };

  return (
    <div className="vi-composer">
      {quickPrompts.length > 0 && !voice.active && countdownMs === null && (
        <div className="vi-chips">
          {quickPrompts.map((q) => (
            <button
              key={q}
              type="button"
              className="vi-chip"
              disabled={disabled || isTaskActive}
              onClick={() => setText(q)}
            >
              {q}
            </button>
          ))}
        </div>
      )}

      {voice.active && (
        <div className="vi-voice-bar" data-testid="voice-listening-bar">
          <span>正在本地语音识别：{voice.partialText || listeningPrompt}</span>
          <button
            type="button"
            className="vi-btn"
            style={{ height: 24, padding: '0 8px' }}
            onClick={onStopVoice}
          >
            结束说话
          </button>
        </div>
      )}

      {countdownMs !== null && (
        <div className="vi-countdown-bar" data-testid="voice-countdown-bar">
          <span>{(countdownMs / 1000).toFixed(1)} 秒后自动发送指令…</span>
          <button
            type="button"
            className="vi-btn"
            style={{ height: 24, padding: '0 8px' }}
            onClick={clearCountdown}
            data-testid="cancel-countdown-btn"
          >
            取消自动发送
          </button>
        </div>
      )}

      {voice.lastError && <div className="vi-hint">{voice.lastError}</div>}

      <textarea
        className="vi-textarea"
        placeholder={placeholder}
        value={text}
        disabled={disabled}
        onChange={(e) => {
          if (countdownMs !== null) clearCountdown();
          setText(e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.shiftKey) {
            e.preventDefault();
            handleManualSend();
          }
        }}
        data-testid="prompt-input"
      />

      <div className="vi-composer-actions">
        <button
          type="button"
          className="vi-btn"
          disabled={disabled || isTaskActive || !voiceAvailable}
          onClick={voice.active ? onStopVoice : onStartVoice}
          data-testid="voice-btn"
        >
          {voice.active ? '停止录音' : '本地语音输入'}
        </button>

        {isTaskActive ? (
          <button
            type="button"
            className="vi-btn vi-btn-danger"
            onClick={onCancelTask}
            data-testid="composer-stop-btn"
          >
            立即停止任务
          </button>
        ) : (
          <button
            type="button"
            className="vi-btn vi-btn-primary"
            disabled={disabled || !text.trim()}
            onClick={handleManualSend}
            data-testid="send-btn"
          >
            发送任务
          </button>
        )}
      </div>
    </div>
  );
};
