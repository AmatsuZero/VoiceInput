package appdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/driver"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

// BrowserAppDriver adapts the existing BrowserDriver + ClientRegistry into the unified AppDriver contract
// without modifying a single line of WebExtensionDriver or existing browser_* tool behavior.
type BrowserAppDriver struct {
	browserDriver driver.BrowserDriver
	clients       *gateway.ClientRegistry
}

// NewBrowserAppDriver creates a BrowserAppDriver wrapper.
func NewBrowserAppDriver(bd driver.BrowserDriver, clients *gateway.ClientRegistry) *BrowserAppDriver {
	return &BrowserAppDriver{
		browserDriver: bd,
		clients:       clients,
	}
}

func (b *BrowserAppDriver) AppID() string       { return "browser" }
func (b *BrowserAppDriver) DisplayName() string { return "浏览器 (Chrome / Safari / Firefox)" }

func (b *BrowserAppDriver) Capabilities() AppCapabilities {
	return AppCapabilities{
		SupportsContext:   true,
		SupportsPreview:   true,
		SupportsHostPanel: true,
		UndoTier:          UndoTierManualOnly,
	}
}

func (b *BrowserAppDriver) ProbeHealth(_ context.Context) (AppHealth, error) {
	online := false
	status := "未检测到已连接的浏览器扩展"
	if b.clients != nil {
		if info, ok := b.clients.SelectPreferred(""); ok {
			online = true
			status = fmt.Sprintf("已连接 %s 扩展", info.BrowserType)
		}
	}
	return AppHealth{
		AppID:         b.AppID(),
		DisplayName:   b.DisplayName(),
		Enabled:       true,
		Installed:     true,
		Online:        online,
		StatusMessage: status,
	}, nil
}

// ListTools returns empty because browser_* tools are registered directly on the root MCP server for 100% backward compatibility.
func (b *BrowserAppDriver) ListTools(_ context.Context) ([]MCPToolSpec, error) {
	return nil, nil
}

func (b *BrowserAppDriver) CallTool(_ context.Context, _ string, toolName string, _ json.RawMessage) (ToolCallResult, error) {
	return ToolCallResult{
		OK:        false,
		IsError:   true,
		ErrorCode: string(protocol.ErrInvalidMessage),
		ErrorMsg:  fmt.Sprintf("browser tool %q must be invoked via native browser_* tools", toolName),
	}, nil
}

func (b *BrowserAppDriver) GetContext(_ context.Context) (AppContext, error) {
	ctxObj := AppContext{
		AppID:       b.AppID(),
		DisplayName: b.DisplayName(),
	}
	if b.clients != nil {
		if info, ok := b.clients.SelectPreferred(""); ok {
			ctxObj.DocumentName = info.BrowserType
		}
	}
	return ctxObj, nil
}

func (b *BrowserAppDriver) CreateCheckpoint(_ context.Context, taskID string, _ string) (*CheckpointHandle, error) {
	return &CheckpointHandle{
		CheckpointID: protocol.NewID("ckpt"),
		AppID:        b.AppID(),
		TaskID:       taskID,
		Tier:         UndoTierManualOnly,
		CreatedAt:    time.Now().UnixMilli(),
	}, nil
}

func (b *BrowserAppDriver) RollbackCheckpoint(_ context.Context, handle CheckpointHandle, _ bool) (RollbackResult, error) {
	return RollbackResult{
		OK:                   false,
		CheckpointID:         handle.CheckpointID,
		VerifiedStateSummary: "浏览器操作不支持一键快照撤销，请在页面中手动撤销",
	}, protocol.NewCodedError(protocol.ErrInvalidMessage, "browser driver uses tier3_manual_only")
}

func (b *BrowserAppDriver) CapturePreview(_ context.Context, _ string) (*PreviewFrame, error) {
	return nil, nil
}

func (b *BrowserAppDriver) AbortTask(_ context.Context, _ string) error { return nil }
func (b *BrowserAppDriver) ShutdownIdle(_ context.Context) error        { return nil }
