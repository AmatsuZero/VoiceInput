import React, { useEffect, useRef, useState } from 'react';
import type { VoiceAutoSendMode } from '../../policy/settings-store';
import type { VoiceState } from '../../background/session-store';

interface VoiceComposerProps {
  voice: VoiceState;
  voiceAvailable: boolean;
  voiceAutoSendMode: VoiceAutoSendMode;
  disabled: boolean;
  isTaskActive: boolean;
  onStartVoice: () => void;
  onStopVoice: () => void;
  onSubmitPrompt: (prompt: string) => void;
  onCancelTask: () => void;
  showQuickChips: boolean;
}

const QUICK_PROMPTS = [
  '帮我打开抖音，找 MrBeast 播放量最高的视频',
  '总结当前页面的核心内容',
  '提取当前页面的主要链接和标题',
];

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
  showQuickChips,
}) => {
  const [text, setText] = useState('');
  const [countdownMs, setCountdownMs] = useState<number | null>(null);
  const lastHandledFinalSeq = useRef(voice.finalSeq);
  const timerRef = useRef<number | null>(null);

  const clearCountdown = () => {
    if (timerRef.current !== null) {
      window.clearInterval(timerRef.current);
      timerRef.current = null;
    }
    setCountdownMs(null);
  };

  useEffect(() => {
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
            onSubmitPrompt(transcript);
            setText('');
          } else {
            setCountdownMs(remaining);
          }
        }, 100);
      }
    }
  }, [voice.finalSeq, voice.finalText, voiceAutoSendMode, disabled, isTaskActive, onSubmitPrompt]);

  useEffect(() => () => clearCountdown(), []);

  const handleManualSend = () => {
    const trimmed = text.trim();
    if (!trimmed || disabled || isTaskActive) return;
    clearCountdown();
    onSubmitPrompt(trimmed);
    setText('');
  };

  return (
    <div className="vi-composer">
      {showQuickChips && !voice.active && countdownMs === null && (
        <div className="vi-chips">
          {QUICK_PROMPTS.map((q) => (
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
          <span>
            正在本地语音识别：{voice.partialText || '请说出你想让浏览器完成的任务…'}
          </span>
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
        placeholder="用自然语言描述想在当前页面完成的任务，或点击下方「语音输入」…"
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
