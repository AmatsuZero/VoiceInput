# Capability Spec: 3-Tier Undo & Before/After Preview Engine

## ADDED Requirements

### Requirement: Explicit 3-Tier Undo Coverage & Honest Degradation
Each `AppDriver` MUST declare its `UndoTier` (`tier1_native_transaction`, `tier2_hub_snapshot`, or `tier3_manual_only`). Undo guarantees MUST cover in-document scene, canvas, layer, or active timeline edits only; disk-external exports and project-level deletions MUST require pre-execution Way-A approval rather than claiming rollback coverage.

#### Scenario: Tier-3 driver renders honest manual-undo status
- **GIVEN** a generic external MCP app with `UndoTier = "tier3_manual_only"`
- **WHEN** a task finishes in the floating HUD
- **THEN** the HUD MUST display a "手动撤销模式（⌘Z）" indicator and MUST NOT render an interactive One-Click Rollback button.

### Requirement: Blender Tier-2 Checkpoint Without Filepath Pollution
Before modifying a Blender scene, Hub MUST snapshot the scene via `save_as_mainfile(copy=True)` into a `0700` private checkpoint directory, and on rollback MUST restore scene state without leaving `bpy.data.filepath` pointing at the temporary checkpoint path.

#### Scenario: User rolls back an edited saved Blender project and presses ⌘S
- **GIVEN** a Blender session on `/Users/example/shot01.blend` with a valid Tier-2 checkpoint
- **WHEN** the user clicks One-Click Rollback
- **THEN** Blender MUST restore the exact pre-task scene objects/materials/lights and verify scene object parity
- **AND** `bpy.data.filepath` MUST NOT point inside `bridge/checkpoints/` so a subsequent `⌘S` never writes into temporary storage.

### Requirement: Checkpoint Failure / Budget Admission Gate
Tier-2 snapshots MUST enforce a retention ceiling of the latest 10 tasks, 500 MB total, and 24 hours via LRU eviction. If a checkpoint cannot be created (e.g., project exceeds 500 MB budget, disk full, or host refuses history creation), Hub MUST pause task startup and prompt the user.

#### Scenario: Large Blender file exceeds 500 MB snapshot budget
- **GIVEN** a Blender project whose snapshot admission check fails the 500 MB budget
- **WHEN** `app_session_start` attempts to create a checkpoint
- **THEN** Hub MUST pause before dispatching modifying tools and display a HUD prompt offering exactly two choices: "取消任务" or "无一键撤销继续（降级为本轮手动 ⌘Z）"
- **AND** Hub MUST NEVER silently proceed without user consent.

### Requirement: Post-Task Human Edit Protection on Rollback
Upon task completion, drivers supporting Tier-1 or Tier-2 undo MUST capture `postTaskStateId`. Before executing any rollback (triggered either via HUD or `app_rollback`), the driver MUST compare current document state against `postTaskStateId`.

#### Scenario: User manually tweaks document after AI round completes
- **GIVEN** a completed Photoshop or Blender voice round with recorded `postTaskStateId`
- **WHEN** the user manually edits the document and then clicks One-Click Rollback
- **THEN** Hub MUST detect state divergence, return `POST_TASK_MANUAL_EDIT`, and display a confirmation prompt warning that manual edits will also be reverted before executing rollback.

### Requirement: Photoshop Tier-1 Hybrid History Transaction
`AppAdapters/photoshop-uxp` MUST implement `vi_checkpoint_create` by recording the active document ID and `preTaskHistoryStateId = doc.activeHistoryState.id`, execute individual tool mutations inside short-lived `core.executeAsModal` + `hostControl.suspendHistory` calls (never holding a modal lock across LLM round-trips), and restore `preTaskHistoryStateId` in a single step on `vi_checkpoint_rollback`.

#### Scenario: User switches active Photoshop document before clicking Rollback
- **GIVEN** a Tier-1 checkpoint bound to document A
- **WHEN** the user switches Photoshop focus to document B and triggers rollback
- **THEN** the plugin MUST refuse silent rollback and return `DOCUMENT_CHANGED`.

### Requirement: Bounded Before/After Preview Frames
Drivers supporting preview MUST compress frames to width ≤ 800 px and payload ≤ 600 KB, retain them in memory only for the active/review task lifecycle, and release frame memory when a new task begins or the HUD idles for 10 minutes.
