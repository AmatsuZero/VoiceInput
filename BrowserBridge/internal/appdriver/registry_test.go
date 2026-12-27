package appdriver

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"
)

type fakeDriver struct {
	id        string
	name      string
	shutdowns atomic.Int32
	undoTier  UndoTier
}

func (f *fakeDriver) AppID() string       { return f.id }
func (f *fakeDriver) DisplayName() string { return f.name }
func (f *fakeDriver) Capabilities() AppCapabilities {
	return AppCapabilities{SupportsContext: true, UndoTier: f.undoTier}
}
func (f *fakeDriver) ProbeHealth(_ context.Context) (AppHealth, error) {
	return AppHealth{AppID: f.id, DisplayName: f.name, Online: true}, nil
}
func (f *fakeDriver) ListTools(_ context.Context) ([]MCPToolSpec, error) { return nil, nil }
func (f *fakeDriver) CallTool(_ context.Context, _ string, _ string, _ json.RawMessage) (ToolCallResult, error) {
	return ToolCallResult{OK: true}, nil
}
func (f *fakeDriver) GetContext(_ context.Context) (AppContext, error) {
	return AppContext{AppID: f.id, DisplayName: f.name}, nil
}
func (f *fakeDriver) CreateCheckpoint(_ context.Context, taskID string, _ string) (*CheckpointHandle, error) {
	return &CheckpointHandle{CheckpointID: "ckpt-1", AppID: f.id, TaskID: taskID, Tier: f.undoTier}, nil
}
func (f *fakeDriver) RollbackCheckpoint(_ context.Context, handle CheckpointHandle, _ bool) (RollbackResult, error) {
	return RollbackResult{OK: true, CheckpointID: handle.CheckpointID}, nil
}
func (f *fakeDriver) CapturePreview(_ context.Context, _ string) (*PreviewFrame, error) {
	return nil, nil
}
func (f *fakeDriver) AbortTask(_ context.Context, _ string) error { return nil }
func (f *fakeDriver) ShutdownIdle(_ context.Context) error {
	f.shutdowns.Add(1)
	return nil
}

func TestRegistryCatalogPriorityAndIdleReaping(t *testing.T) {
	reg := NewRegistry(2 * time.Minute)
	if len(reg.ListCatalog()) < 6 {
		t.Fatalf("expected embedded default catalog with >= 6 apps, got %d", len(reg.ListCatalog()))
	}

	blender := &fakeDriver{id: "blender", name: "Blender", undoTier: UndoTierHubSnapshot}
	ps := &fakeDriver{id: "photoshop", name: "Adobe Photoshop", undoTier: UndoTierNativeTransaction}
	reg.Register(blender)
	reg.Register(ps)

	_ = reg.SetEnabled(context.Background(), "blender", true)
	_ = reg.SetEnabled(context.Background(), "photoshop", true)

	// Frontmost app should sort first.
	resolved := reg.SetFrontmostBundleID("com.adobe.Photoshop")
	if resolved != "photoshop" {
		t.Fatalf("expected photoshop frontmost resolution, got %q", resolved)
	}
	enabled := reg.EnabledDrivers()
	if len(enabled) != 2 || enabled[0].AppID() != "photoshop" {
		t.Fatalf("expected photoshop prioritized first, got %+v", enabled)
	}

	// Touch both and test idle reaping excluding active app.
	reg.TouchUsage("blender")
	reg.TouchUsage("photoshop")

	future := time.Now().Add(3 * time.Minute)
	reaped := reg.ReapIdle(context.Background(), future, "blender")
	if reaped != 1 {
		t.Fatalf("expected exactly 1 idle driver reaped (photoshop), got %d", reaped)
	}
	if ps.shutdowns.Load() != 1 {
		t.Fatalf("expected photoshop ShutdownIdle called once, got %d", ps.shutdowns.Load())
	}
	if blender.shutdowns.Load() != 0 {
		t.Fatalf("expected active blender driver NOT reaped, got %d", blender.shutdowns.Load())
	}
}
