package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/marcfargas/go-mapi/internal/mapi"
	"github.com/marcfargas/go-mapi/internal/mapi/update"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App is the main application struct that bridges Wails and the system tray.
type App struct {
	ctx                  context.Context
	trayEnd              func()
	watcher              *mapi.EmailWatcher // initialized in startup
	bridge               *watcherBridge     // initialized in startup
	presence             *appPresence       // refreshes app presence for the interceptor
	componentState       *appComponentState // versioned counterpart signal for the interceptor
	componentHealth      componentHealthStore
	adminInstall         *adminInstallCoordinator
	startupService       startupService
	auth                 *AuthManager // OAuth token lifecycle
	sessionEndCancel     func()       // cancels the session-end message pump
	shutdownCtx          context.Context
	shutdownCancel       context.CancelFunc
	machineOperations    machineOperations
	machineAdmissionOpen func(context.Context) (bool, error)
	machineDrainTicks    <-chan time.Time
	machineQuit          func()
	machineQuitOnce      sync.Once

	// visibilityMu guards `visible`. Read by the tray goroutine (toggleWindow)
	// and written by showWindow / hideWindow / beforeClose.
	visibilityMu sync.Mutex
	visible      bool

	// intentionalQuit is set true by the tray Quit menu BEFORE calling wruntime.Quit,
	// so beforeClose can distinguish a "quit-now" from "X button = hide-to-tray".
	// Read/written across goroutines — atomic for race safety.
	intentionalQuit atomic.Bool

	// Pause state: session-only per D-15. sync.Mutex-guarded bool.
	// NOT persisted — resets on every app start to prevent silent "forgot-I-paused" failures.
	pauseMu sync.Mutex
	paused  bool

	// Settings: RWMutex-guarded. UI reads frequently (tooltip, mode toggle);
	// writes only on user mode-toggle click (single-writer invariant, D-13).
	settingsMu    sync.RWMutex
	settings      AppSettings
	settingsIssue *SettingsIssue

	// Automode goroutine handle. Started in startup; stopped in shutdown.
	automode *automode

	// Backlog skip-set (D-10): emails that failed automode with errorCategory
	// "signed-out" during a signed-out window stay manual after re-auth.
	// In-memory only — NEVER persisted. Pruned on every queue-update to
	// release memory for emails the user manually drafted or dismissed.
	backlogSkipMu sync.Mutex
	backlogSkip   map[string]struct{}

	// lastErrorMsg holds the most recent error message for tray display (D-16 priority 1).
	// Set by: watcher init/start failure, SetTrayError caller paths.
	// Cleared on: successful sign-in (SetTrayIdle), or explicit clear.
	// Guarded by errorMsgMu.
	errorMsgMu   sync.Mutex
	lastErrorMsg string

	// trayRefreshCh is a 1-slot signal channel (T-9-11: coalesced, drop-if-full).
	// Any app goroutine that changes state relevant to the tray (queue, auth, pause,
	// mode, error) sends here. The tray goroutine drains and calls refreshTrayVisual()
	// on its LockOSThread-ed context — keeping systray.* Win32 HWND affinity intact
	// (T-9-10 mitigation).
	trayRefreshCh chan struct{}

	// --- Phase 11: notify-only update state (REL-03, REL-05) --------
	//
	// The shared engine owns check cadence, metadata validation and update
	// actions. App owns wakeups, settings persistence and presentation.
	updates           *update.Engine
	updateVersion     string
	updateObservation func() (channel, interceptor string)
	updateCheckMu     sync.Mutex
	updateCheckState  update.CheckState
	updateCandidate   update.Candidate

	// updateState is the cached UpdateState snapshot that tray and
	// frontend consume via GetUpdateState. atomic.Pointer so readers
	// never block a background goroutine that is refreshing the state.
	updateState atomic.Pointer[UpdateState]

	// updateWriteMu serializes persistence of LastUpdateCheck via the
	// guarded writer persistLastUpdateCheck. This preserves the
	// single-writer atomic-save invariant that settings.go expects —
	// background cadence goroutines must NEVER call saveSettings
	// directly (11-PATTERNS.md §Seam 1).
	updateWriteMu sync.Mutex

	// updateStateEmitter is the test-injectable hook for observing
	// state-change emissions. Production wires this to wruntime
	// EventsEmit("update-state-changed", ...) in startup; tests set it
	// to a counter to verify the contract without spinning up Wails.
	updateStateEmitter func(UpdateState)

	// updateStateObserver is the in-process observer for tray /
	// notification code that needs to react to state changes. Separate
	// from updateStateEmitter so the Wails event emission path and the
	// in-process notification path never race (Phase 11 Plan 02 —
	// tray_update.go / update_notifications.go). At most one observer
	// is registered at a time; callers that need fan-out wrap their
	// own dispatcher.
	updateStateObserver func(UpdateState)

	// updateSchedulerStop cancels the long-lived 24h scheduler
	// goroutine on shutdown. nil until the scheduler starts.
	updateSchedulerStop context.CancelFunc
}

// NewApp creates a new App instance.
func NewApp() *App {
	// Load persisted settings before any binding, tray handler or frontend
	// query can run. Wails starts OnStartup concurrently with the WebView and
	// dispatches each binding call on its own goroutine, so loading later
	// would let the UI observe (and writes persist) built-in defaults.
	loaded := loadSettings()
	a := &App{
		auth:           NewAuthManager(),
		backlogSkip:    make(map[string]struct{}),
		settings:       loaded.Settings,
		settingsIssue:  loaded.Issue,
		startupService: newStartupService(),
		trayRefreshCh:  make(chan struct{}, 1),
	}
	// Metadata authorization deliberately stops at a verified staged candidate.
	// The parent app-install composition owns the later consent/elevation step,
	// so this app-level coordinator remains fail-closed until that composition
	// is supplied.
	a.adminInstall = newAdminInstallCoordinator(a.refreshComponentHealth, newUnelevatedAdminRepairAttempt(), func(state AdminInstallState) {
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "admin-install-state-changed", state)
		}
	})
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.shutdownCtx, a.shutdownCancel = context.WithCancel(context.Background())
	if !a.startMachineDrain() {
		a.requestMachineQuit()
		return
	}
	// StartHidden: true → visible starts false. Mirror that here so toggleWindow
	// will WindowShow on the first left-click.
	a.setVisible(false)
	if shouldStartTray() {
		a.startTray()
	}

	// Named-event raise dispatcher — wakes when second instance calls SetEvent.
	go waitForRaiseSignal(a.shutdownCtx.Done(), func() {
		a.showWindow()
	})
	go waitForShutdownSignal(a.shutdownCtx.Done(), func() {
		if pendingHandoffRequestsShutdown() {
			logInfo("validated same-user channel handoff requested shutdown")
			a.requestQuit()
		}
	})

	// Session-end handler — WndProc signals shutdown context; drain goroutine handles cleanup.
	cancel, err := registerSessionEndHandler(func() {
		// Non-blocking: just cancel the context. Drain goroutine below does the real work.
		a.shutdownCancel()
	})
	if err != nil {
		logError("session-end handler: %v", err)
	}
	a.sessionEndCancel = cancel

	// Open the per-user queue. The interceptor is intentionally optional here:
	// an empty queue is a normal first-run state.
	if !a.machineStartupCanProceed() {
		return
	}
	watchDir := watcherDir()
	consumer, watcherErr := newQueueConsumer(ctx, watchDir, func(e error) {
		// T-07-22: log infrastructure event only, not email content.
		logError("watcher error: %v", e)
		a.SetTrayError("watcher stopped")
	})
	if watcherErr != nil {
		logError("watcher init: %v", watcherErr)
		a.SetTrayError("watcher init failed")
		wruntime.EventsEmit(a.ctx, "queue-error", watcherErr.Error())
		// Do not leave a previous app run looking healthy when this run cannot
		// consume the interceptor queue.
		if err := clearAppPresence(appDataDir()); err != nil {
			logError("app presence cleanup after watcher init failure: %v", err)
		}
		if err := clearAppComponentState(appDataDir()); err != nil {
			logError("app component state cleanup after watcher init failure: %v", err)
		}
	} else {
		a.watcher = consumer.watcher
		a.bridge = consumer.bridge
		a.presence = newAppPresence(appDataDir())
		if err := a.presence.start(a.shutdownCtx); err != nil {
			// Presence enables an interceptor warning only; it must not prevent
			// the user application from processing their queue.
			logError("app presence start: %v", err)
		}
		a.componentState = newAppComponentState(appDataDir(), Version)
		if err := a.componentState.start(a.shutdownCtx); err != nil {
			// A fresh presence marker without readable version state deliberately
			// makes the interceptor fail loudly instead of accepting an unknown pair.
			logError("app component state start: %v", err)
		}
	}
	a.startComponentHealthLoop(a.shutdownCtx)
	go registerShareTarget(a.shutdownCtx)

	// Bounded async drain — runs on shutdownCtx cancel (session end or normal shutdown).
	// Registered AFTER watcher + bridge exist so nil checks are not needed in most paths.
	go runBoundedDrain(a.shutdownCtx, func() {
		if consumer != nil {
			consumer.Close()
		}
	})

	// Phase 8: load persisted OAuth tokens and emit initial auth-changed.
	// Must run after a.ctx is cached (line 42) and after tray is started
	// (line 47) because SetTrayError is called from bootstrapAuth.
	a.bootstrapAuth()

	// Phase 9: initialize toast notification stack (Windows only; no-op on other platforms).
	// Must run after bootstrapAuth so initToasts can reference ctx. Errors are non-fatal —
	// toasts are best-effort; the app functions without them.
	if err := initToasts(a); err != nil {
		logError("toast: init failed: %v", err)
	}

	// Phase 9: persisted settings (mode field, D-13) were loaded in NewApp,
	// before any binding could run. Report the outcome now that a.ctx exists;
	// do not reload from disk here.
	a.settingsMu.RLock()
	settingsIssue := a.settingsIssue
	settingsMode := a.settings.Mode
	a.settingsMu.RUnlock()
	if settingsIssue != nil {
		logError("settings: %s (%s)", settingsIssue.Message, settingsIssue.Path)
		wruntime.EventsEmit(a.ctx, "settings-issue", settingsIssue)
	} else {
		logInfo("settings loaded: mode=%s", settingsMode)
	}

	// Phase 9: start automode goroutine. Gated on mode + paused at drain time.
	// Wire pruneBacklogSkip after every queue-update emit (D-10: backlog cleanup).
	if !a.machineStartupCanProceed() {
		return
	}
	if a.bridge != nil {
		a.automode = newAutomode(a, a.bridge.AutomodeWake())
		a.automode.start()
		logInfo("automode started")

		// knownIds seeds to the current queue at startup to prevent stale emails
		// from triggering arrival toasts (NOTIF-04: no spam on app restart).
		initialSnap := a.watcher.Snapshot()
		knownIds := make(map[string]struct{}, len(initialSnap))
		for _, e := range initialSnap {
			knownIds[e.Id] = struct{}{}
		}

		a.bridge.SetAfterDispatch(func() {
			if a.watcher == nil {
				return
			}
			snap := a.watcher.Snapshot()
			currentIds := make(map[string]struct{}, len(snap))
			for _, e := range snap {
				currentIds[e.Id] = struct{}{}
			}
			// Detect newly arrived emails (present now but not in knownIds) and
			// fire arrival toasts. Only emails that arrive while the app is running
			// get toasts — seeded IDs are silently absorbed (NOTIF-04).
			for _, e := range snap {
				if _, seen := knownIds[e.Id]; !seen {
					emitArrivalToast(a, e)
					knownIds[e.Id] = struct{}{}
				}
			}
			// Prune knownIds for emails that left the queue (drafted / dismissed)
			// to avoid unbounded memory growth in long-running sessions.
			for id := range knownIds {
				if _, ok := currentIds[id]; !ok {
					delete(knownIds, id)
				}
			}
			a.pruneBacklogSkip(currentIds)
			// Signal tray to refresh icon + tooltip (queue count may have changed).
			a.signalTrayRefresh()
			a.refreshComponentHealth()
		})
	}

	// Phase 11: initialize notify-only update service and wire Wails
	// event emission. Failing to build the update fetcher is non-fatal
	// — the app still runs; we just never detect updates until next
	// start (D-04 silent-failure invariant extends to the updater
	// bootstrap itself).
	if engine := newAppUpdateEngine(); engine != nil {
		a.updates = engine
		a.updateVersion = Version
		if last, err := time.Parse(time.RFC3339, a.settings.LastUpdateCheck); err == nil {
			a.updateCheckState.LastAttemptAt = last
			a.updateCheckState.NextAttemptAt = last.Add(updateCheckWindow)
		}
		a.updateState.Store(&UpdateState{
			CurrentVersion: Version,
			Enabled:        a.settings.UpdateChecksEnabled,
			LastCheckedAt:  a.settings.LastUpdateCheck,
		})
		a.updateStateEmitter = func(state UpdateState) {
			if a.ctx != nil {
				wruntime.EventsEmit(a.ctx, "update-state-changed", state)
			}
		}
		// Phase 11 Plan 02: in-process notification helper. Subscribes
		// to update-state fan-out and fires a tray toast on flip-to-
		// available. Silent on failures per D-04; never touches the
		// installer binary (D-03).
		a.wireUpdateNotifications()
		// REL-03: startup check runs on a goroutine so network IO does
		// not delay main-window readiness. MaybeCheck inside
		// runStartupUpdateCheck enforces opt-out + 24h cadence.
		go a.runStartupUpdateCheck(a.shutdownCtx)
		// Long-lived recurring cadence — a session open for days still
		// rechecks every 24h (scheduler ticks hourly but the cadence
		// gate enforces the 24h floor).
		a.startUpdateScheduler()
		logInfo("updates: service ready (enabled=%v)", a.settings.UpdateChecksEnabled)
	}

	logInfo("startup complete (version %s, watching %s)", Version, watchDir)
}

func (a *App) shutdown(ctx context.Context) {
	// Stop automode goroutine before cancelling shutdownCtx so any in-flight
	// draftOne call has a chance to observe context cancellation cleanly.
	if a.automode != nil {
		a.automode.stop()
	}
	// Phase 11: stop the long-lived update scheduler before cancelling
	// shutdownCtx so the ticker goroutine exits cleanly.
	if a.updateSchedulerStop != nil {
		a.updateSchedulerStop()
	}
	// Normal Wails shutdown path: cancel context (drain goroutine handles cleanup via runBoundedDrain).
	if a.shutdownCancel != nil {
		a.shutdownCancel()
	}
	if a.sessionEndCancel != nil {
		a.sessionEndCancel()
	}
	if a.trayEnd != nil {
		a.trayEnd()
	}
	// Note: direct watcher.Stop / bridge.Close calls are handled by runBoundedDrain.
	// Idempotency (Plan 01 Test 7 + sync.Once) makes double-stop safe anyway.
	logInfo("shutdown complete")
}

// beforeClose runs when Wails is about to quit (X button OR wruntime.Quit).
// Returning true cancels the quit; returning false lets it proceed.
//
// We use this as the unified "should we hide-to-tray vs really quit" gate, so that:
//   - X button → hide-to-tray (intentionalQuit is false, default)
//   - Tray "Quit" menu → process exits (tray sets intentionalQuit=true before calling
//     wruntime.Quit, so this gate returns false and Wails terminates)
//
// HideWindowOnClose is intentionally NOT set in main.go — Wails would otherwise hide
// the window directly without invoking beforeClose, and we'd lose visibility tracking
// (Bug A) and the chance to gate the Quit menu (Bug B).
func (a *App) beforeClose(ctx context.Context) (prevent bool) {
	if a.intentionalQuit.Load() {
		// Tray Quit menu fired; let Wails terminate.
		return false
	}
	// X button (or any other quit attempt without intent): hide to tray.
	wruntime.WindowHide(ctx)
	a.setVisible(false)
	return true
}

// Visibility tracking helpers — read/written from the tray goroutine.
//
// Wails does not expose a WindowIsVisible runtime API on Windows (only IsNormal,
// IsMaximised, IsMinimised, IsFullscreen — none of which reflect WindowHide state).
// So we maintain visibility ourselves: setVisible is called whenever showWindow /
// hideWindow / beforeClose run, and toggleWindow consults isVisible() to decide.
func (a *App) setVisible(v bool) {
	a.visibilityMu.Lock()
	a.visible = v
	a.visibilityMu.Unlock()
}

func (a *App) isVisible() bool {
	a.visibilityMu.Lock()
	defer a.visibilityMu.Unlock()
	return a.visible
}

// requestQuit marks the quit as user-initiated (so beforeClose lets it through)
// and asks Wails to terminate. Called by the tray Quit menu.
func (a *App) requestQuit() {
	a.intentionalQuit.Store(true)
	wruntime.Quit(a.ctx)
}

// GetQueue returns the live watcher snapshot. Returns nil if watcher is not yet started.
// Replaces the Plan 02 stub with the real watcher-backed query.
func (a *App) GetQueue() []mapi.EmailWithId {
	if a.watcher == nil {
		return nil
	}
	return a.watcher.Snapshot()
}

// --- Pause / mode / backlog helpers (D-10, D-14, D-15) ---

// isPaused returns the current session-only pause state.
func (a *App) isPaused() bool {
	a.pauseMu.Lock()
	defer a.pauseMu.Unlock()
	return a.paused
}

// SetPaused updates the session-only pause state and emits pause-changed.
// Does NOT persist (D-15). Exposed as a Wails binding in Plan 04 via
// PauseWatching() / ResumeWatching() wrappers.
func (a *App) SetPaused(v bool) {
	finish, err := a.beginMachineOperation(context.Background())
	if err != nil {
		return
	}
	defer finish()
	a.pauseMu.Lock()
	changed := a.paused != v
	a.paused = v
	a.pauseMu.Unlock()
	if changed {
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "pause-changed", v)
		}
		// Signal tray goroutine to refresh icon + tooltip (T-9-10: must run on tray thread).
		a.signalTrayRefresh()
	}
}

// setLastError updates the last error message for tray display (D-16 priority 1).
// Only signals the tray refresh channel when the message actually changes, to avoid
// wake storms when multiple error paths converge on the same message (T-9-11).
func (a *App) setLastError(msg string) {
	a.errorMsgMu.Lock()
	changed := a.lastErrorMsg != msg
	a.lastErrorMsg = msg
	a.errorMsgMu.Unlock()
	if changed {
		a.signalTrayRefresh()
	}
}

// getLastError returns the current error message for tray display.
func (a *App) getLastError() string {
	a.errorMsgMu.Lock()
	defer a.errorMsgMu.Unlock()
	return a.lastErrorMsg
}

// signalTrayRefresh is the single entry point for all app-goroutine code that
// wants the tray icon/tooltip to refresh. Non-blocking — drops the signal if
// the 1-slot channel is already full (T-9-11: burst coalescing). The tray goroutine
// reads the latest snapshot on each wake, so no state is lost by dropping signals.
func (a *App) signalTrayRefresh() {
	select {
	case a.trayRefreshCh <- struct{}{}:
	default:
	}
}

// getMode returns the current mode ("manual" or "auto-draft"). An empty
// value means the persisted settings are invalid; callers must not describe
// that state as manual.
func (a *App) getMode() string {
	a.settingsMu.RLock()
	defer a.settingsMu.RUnlock()
	return a.settings.Mode
}

// setMode updates the in-memory mode AND persists via saveSettings. Rejects
// values other than "manual" and "auto-draft". Must be called only from a
// Wails binding (UI thread) — single-writer invariant from settings.go (D-13).
// Wakes automode so it immediately re-checks mode when switching to "auto-draft".
func (a *App) setMode(mode string) error {
	finish, err := a.beginMachineOperation(context.Background())
	if err != nil {
		return err
	}
	defer finish()
	if mode != "manual" && mode != "auto-draft" {
		return fmt.Errorf("setMode: invalid mode %q", mode)
	}
	a.settingsMu.Lock()
	a.settings.Mode = mode
	s := a.settings
	if err := saveSettings(s); err != nil {
		a.settingsMu.Unlock()
		return err
	}
	a.settingsIssue = nil
	a.settingsMu.Unlock()
	// Wake automode so it re-checks mode immediately if we just switched ON.
	// Non-blocking; harmless if automode is nil (pre-startup) or already idle.
	if a.bridge != nil {
		select {
		case a.bridge.automodeWake <- struct{}{}:
		default:
		}
	}
	// Signal tray to refresh tooltip (mode segment in D-17 changes on mode flip).
	a.signalTrayRefresh()
	return nil
}

// isBacklogSkipped reports whether an email id is in the D-10 backlog-skip set.
func (a *App) isBacklogSkipped(id string) bool {
	a.backlogSkipMu.Lock()
	defer a.backlogSkipMu.Unlock()
	_, ok := a.backlogSkip[id]
	return ok
}

// markBacklogSkipped adds id to the D-10 backlog-skip set. Called by automode
// on first invalid_grant so post-re-auth drains leave the row for manual review.
func (a *App) markBacklogSkipped(id string) {
	a.backlogSkipMu.Lock()
	defer a.backlogSkipMu.Unlock()
	a.backlogSkip[id] = struct{}{}
}

// pruneBacklogSkip removes entries whose ids are absent from currentIds. Called
// after each queue-update event (via bridge.afterDispatch) so dismissed or
// manually-drafted rows do not permanently occupy memory for the session lifetime.
func (a *App) pruneBacklogSkip(currentIds map[string]struct{}) {
	a.backlogSkipMu.Lock()
	defer a.backlogSkipMu.Unlock()
	for id := range a.backlogSkip {
		if _, ok := currentIds[id]; !ok {
			delete(a.backlogSkip, id)
		}
	}
}

// ---- Phase 9 bindings (QUEUE-02/03/04, SHELL-02) ----

// validateEmailID is the shared validator for CreateDraftForID + DismissEmail.
// IDs are 64-char hex SHA256 hashes from the watcher (see internal/mapi/watcher.go).
// Any non-hex / wrong-length input is a frontend bug or tampering — reject early
// with a typed error (T-9-08 mitigation).
func validateEmailID(id string) error {
	if id == "" {
		return errors.New("email id: empty")
	}
	if len(id) > 128 {
		return errors.New("email id: too long")
	}
	return nil
}

// CreateDraftForID runs the Gmail draft-creation flow for a single queued
// email in response to a user action (row Create draft button).
//
// Emits `auto-draft-result` with the same shape as automode (Plan 03) so
// the frontend can hydrate the drafted flash / error badge uniformly.
// Unlike automode, does NOT mark the email as backlog-skipped on invalid_grant —
// the user explicitly triggered this call; backlog-skip only applies to
// background auto-draft attempts (D-10).
func (a *App) CreateDraftForID(id string) error {
	finish, err := a.beginMachineOperation(context.Background())
	if err != nil {
		return err
	}
	defer finish()
	if err := validateEmailID(id); err != nil {
		return err
	}
	if a.watcher == nil {
		return errors.New("watcher not ready")
	}
	// Confirm the id is actually in the queue — returns a useful error to
	// the frontend rather than propagating a Gmail call with empty body.
	var target *mapi.EmailWithId
	for _, e := range a.watcher.Snapshot() {
		if e.Id == id {
			e := e
			target = &e
			break
		}
	}
	if target == nil {
		// Idempotency path — row already processed / dismissed. Log + return nil.
		logInfo("CreateDraftForID: id %s no longer in queue", safeIDPrefix(id))
		return nil
	}
	if a.automode != nil {
		if !a.automode.tryAcquire(id) {
			logInfo("CreateDraftForID: id %s already in flight", safeIDPrefix(id))
			return nil
		}
		defer a.automode.release(id)
	}

	ctx, cancel := context.WithTimeout(a.shutdownCtx, 30*time.Second)
	defer cancel()

	callErr := a.MakeAuthenticatedGmailCall(ctx, func(token string) (int, error) {
		gc := mapi.NewGmailClientWithBase(token, gmailBaseURLOverride)
		_, err := gc.CreateDraftContext(ctx, target.Message)
		if err != nil {
			if err.Error() == "token expired" {
				return 401, err
			}
			return 500, err
		}
		return 200, nil
	})
	if callErr != nil {
		category := classifyAutomodeError(callErr)
		// QUICK-260423-tk6: include the raw error alongside the category so
		// Marc (and app.log triage) can distinguish "attachment not found"
		// from a Gmail 5xx without tailing interceptor logs. The category
		// set is unchanged — the reason is a diagnostic string, not a new
		// classification axis.
		logError("CreateDraftForID: draft %s failed: category=%s err=%v",
			safeIDPrefix(id), category, callErr)
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "auto-draft-result", map[string]any{
				"emailId":       id,
				"success":       false,
				"errorCategory": category,
				"reason":        callErr.Error(),
			})
		}
		// Error toast fires regardless of window state (D-11: errors always surface).
		emitErrorToast(a, category, id)
		return callErr
	}
	if err := a.watcher.MarkProcessed(id); err != nil {
		logError("CreateDraftForID: MarkProcessed %s: %v", safeIDPrefix(id), err)
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "auto-draft-result", map[string]any{
				"emailId": id, "success": false, "errorCategory": "queue", "reason": err.Error(),
			})
		}
		return fmt.Errorf("queue acknowledgement: %w", err)
	}
	// Draft-success toast: only when window is hidden (D-11). Subject is safe to
	// include per UI-SPEC; privacy is preserved (no body text, no recipient email).
	if target.Message != nil {
		emitDraftSuccessToast(a, target.Message.Subject, id)
	}
	// Clear the arrival + error toasts for this email from Action Center (NOTIF-05).
	clearToastForEmail(id)
	if a.ctx != nil {
		wruntime.EventsEmit(a.ctx, "auto-draft-result", map[string]any{
			"emailId": id,
			"success": true,
		})
	}
	return nil
}

// DismissEmail removes a queued email's JSON file without creating a draft.
// Does NOT require auth (user may dismiss while signed out). Idempotent via
// watcher.Delete (Plan 03 Task 1). Emits no event — queue-update fires
// automatically from the watcher fsnotify path.
func (a *App) DismissEmail(id string) error {
	finish, err := a.beginMachineOperation(context.Background())
	if err != nil {
		return err
	}
	defer finish()
	if err := validateEmailID(id); err != nil {
		return err
	}
	if a.watcher == nil {
		return errors.New("watcher not ready")
	}
	if err := a.watcher.Delete(id); err != nil {
		return fmt.Errorf("dismiss %s: %w", safeIDPrefix(id), err)
	}
	// Clear arrival + error toasts for this email from Action Center (NOTIF-05).
	clearToastForEmail(id)
	return nil
}

// GetSettings returns the in-memory AppSettings. Frontend reads this once on
// mount to hydrate the ModeToggle; subsequent changes flow through SaveSettings.
func (a *App) GetSettings() AppSettings {
	a.settingsMu.RLock()
	defer a.settingsMu.RUnlock()
	return a.settings
}

// GetSettingsState returns both the effective settings and any issue that
// prevented the existing file from loading. The frontend uses this binding so
// invalid configuration cannot disappear behind defaults.
func (a *App) GetSettingsState() SettingsLoadResult {
	a.settingsMu.RLock()
	defer a.settingsMu.RUnlock()
	return SettingsLoadResult{Settings: a.settings, Issue: a.settingsIssue}
}

// SaveSettings persists AppSettings to %APPDATA%\go-mapi\settings.json.
// Delegates to setMode for validation + wake-automode-if-mode-flipped. In
// Phase 9 Mode is the only field; future phases may surface more here.
func (a *App) SaveSettings(s AppSettings) error {
	finish, err := a.beginMachineOperation(context.Background())
	if err != nil {
		return err
	}
	defer finish()
	return a.saveSettingsAdmitted(s)
}

func (a *App) saveSettingsAdmitted(s AppSettings) error {
	if s.Mode != "manual" && s.Mode != "auto-draft" {
		return fmt.Errorf("SaveSettings: invalid mode %q", s.Mode)
	}
	ch, ok := normalizeUpdateChannel(s.UpdateChannel)
	if !ok {
		return fmt.Errorf("SaveSettings: invalid update channel %q", s.UpdateChannel)
	}
	s.UpdateChannel = ch
	theme, ok := normalizeTheme(s.Theme)
	if !ok {
		return fmt.Errorf("SaveSettings: invalid theme %q", s.Theme)
	}
	s.Theme = theme
	a.settingsMu.Lock()
	if err := saveSettings(s); err != nil {
		a.settingsMu.Unlock()
		return err
	}
	a.settings = s
	a.settingsIssue = nil
	a.settingsMu.Unlock()
	if a.bridge != nil && s.Mode == "auto-draft" {
		select {
		case a.bridge.automodeWake <- struct{}{}:
		default:
		}
	}
	a.signalTrayRefresh()
	return nil
}

// GetMode is a convenience wrapper. Frontend may prefer GetSettings for
// future-proofing (new fields land in AppSettings, not as parallel bindings).
func (a *App) GetMode() string { return a.getMode() }

// SetMode is a convenience wrapper (matches GetMode for symmetry).
func (a *App) SetMode(mode string) error { return a.setMode(mode) }

// PauseWatching suppresses toasts + halts automode drain (D-14). Session-only
// per D-15; resets on next app start. Watcher keeps running — queue still accrues.
func (a *App) PauseWatching() { a.SetPaused(true) }

// ResumeWatching re-enables toasts + automode drain.
func (a *App) ResumeWatching() { a.SetPaused(false) }

// GetPausedState returns the current session pause state.
func (a *App) GetPausedState() bool { return a.isPaused() }

// ---- Phase 11: update-check bindings (REL-03, REL-05, D-06, D-07) ----

// updateCheckInterval is how often the long-lived scheduler wakes while
// the app stays open. The engine enforces the 24-hour fetch floor.
var updateCheckInterval = 1 * time.Hour

// Recheck the local protected service status independently of the 24-hour
// availability fetch. A stopped service or expired publication must restore
// cached system advice in an already-open window and tray.
const updateStatusRefreshInterval = time.Minute

// GetUpdateState returns the cached notify-only update state for the
// frontend / tray. Always returns a valid snapshot — never nil — so
// callers never need to guard a pointer. If the App has not been
// fully initialised yet, CurrentVersion falls back to main.Version.
func (a *App) GetUpdateState() UpdateState {
	if state := a.updateState.Load(); state != nil {
		snap := *state
		snap.UpdateChannel = a.preferredUpdateChannel()
		return publicUpdateState(snap)
	}
	return publicUpdateState(UpdateState{
		CurrentVersion: Version,
		UpdateChannel:  a.preferredUpdateChannel(),
	})
}

// CheckForUpdatesNow forces an immediate update check, bypassing the
// 24h cadence gate. Exposed as a zero-arg Wails binding (#25) for frontend
// and tray consumers. On failure, the prior cached state is preserved.
func (a *App) CheckForUpdatesNow() error {
	if a.updates == nil {
		return errors.New("updates: service not initialised")
	}
	ctx := a.shutdownCtx
	if ctx == nil {
		ctx = context.Background()
	}
	// Always run through the full manual-check path so LastUpdateCheck
	// is persisted and the state-change emitter fires.
	return a.checkUpdates(ctx, true)
}

// isUpdateChecksEnabled is a small RLock helper so call sites read
// the current opt-out flag without duplicating the mutex dance.
func (a *App) isUpdateChecksEnabled() bool {
	a.settingsMu.RLock()
	defer a.settingsMu.RUnlock()
	return a.settings.UpdateChecksEnabled
}

// preferredUpdateChannel returns the user's configured update channel
// ("stable" or "edge"), falling back to the build's default channel.
func (a *App) preferredUpdateChannel() string {
	a.settingsMu.RLock()
	ch := a.settings.UpdateChannel
	a.settingsMu.RUnlock()
	if normalized, ok := normalizeUpdateChannel(ch); ok && normalized != "" {
		return normalized
	}
	return defaultUpdateChannel()
}

// lastUpdateCheckValue reads the persisted LastUpdateCheck under the
// settings RLock.
func (a *App) lastUpdateCheckValue() string {
	a.settingsMu.RLock()
	defer a.settingsMu.RUnlock()
	return a.settings.LastUpdateCheck
}

// runStartupUpdateCheck is the D-08 "check on startup" path, subject to
// REL-05 opt-out and the REL-03 24h cadence gate. Never blocks startup
// for network IO when called on a goroutine; the synchronous form is
// retained so tests can drive the path deterministically.
func (a *App) runStartupUpdateCheck(ctx context.Context) {
	a.runGatedUpdateCheck(ctx)
}

// updateSchedulerTick is one iteration of the long-lived 24h cadence
// loop. Re-evaluates settings each tick so a user who flips the opt-out
// toggle at runtime is honored immediately. Silent-failure invariant
// applies (D-04).
func (a *App) updateSchedulerTick(ctx context.Context) {
	a.runGatedUpdateCheck(ctx)
}

// runGatedUpdateCheck wakes the shared engine for startup and scheduler
// checks. App handles state caching, persistence and observer notification.
func (a *App) runGatedUpdateCheck(ctx context.Context) {
	if a.updates == nil {
		return
	}
	if err := a.checkUpdates(ctx, false); err != nil {
		logInfo("updates: background check failed: %v", err)
	}
}

// checkUpdates is the app's sole metadata check path. The engine decides
// cadence, validates the response, and produces the action candidate.
func (a *App) checkUpdates(ctx context.Context, force bool) error {
	finish, admissionErr := a.beginMachineOperation(ctx)
	if admissionErr != nil {
		return admissionErr
	}
	defer finish()
	if a.updates == nil {
		return errors.New("updates: engine not initialised")
	}
	a.updateCheckMu.Lock()
	defer a.updateCheckMu.Unlock()
	// The machine policy outranks the user preference and forced checks. Read
	// it under the lock so a queued check sees a change made while it waited.
	effective := currentUpdatePolicy()
	if effective.DisableUpdateChecks {
		return nil
	}
	enabled := a.isUpdateChecksEnabled()
	version := a.updateVersion
	if version == "" {
		version = Version
	}
	channel, interceptor := updateDistributionChannel(), installedInterceptorUpdateVersion()
	if a.updateObservation != nil {
		channel, interceptor = a.updateObservation()
	}
	updateChannel := effective.UpdateChannel
	if updateChannel == "" {
		updateChannel = a.preferredUpdateChannel()
	}
	result, err := a.updates.Check(ctx, update.CheckRequest{
		Enabled: enabled, Force: force, State: a.updateCheckState,
		InstalledVersion: version,
		Installed:        map[string]string{"app": version, "interceptor": interceptor},
		Channel:          channel, UpdateChannel: updateChannel, Track: mapi.ReleaseTrack(version),
	})
	if !result.Checked {
		a.syncUpdateEnabledIntoState(enabled)
		return err
	}
	a.updateCheckState = result.State
	state := UpdateState{CurrentVersion: version, Enabled: enabled, UpdateChannel: updateChannel,
		LastCheckedAt: result.State.LastAttemptAt.UTC().Format(time.RFC3339),
	}
	if !result.State.LastSuccessAt.IsZero() {
		state.LastSuccessfulAt = result.State.LastSuccessAt.UTC().Format(time.RFC3339)
	}
	if err == nil {
		a.updateCandidate = result.Candidate
		state.LatestVersion = result.App.Version
		state.LatestReleaseURL = result.App.ReleaseURL
		state.InstallerURL = result.App.ReleaseURL
		state.UpdateAvailable = result.App.Available
		state.DistributionChannel = result.App.Channel
		state.InterceptorLatestVersion = result.App.InterceptorVersion
		state.InterceptorUpdateAvailable = result.App.InterceptorUpdateAvailable
		state.Compatibility = result.App.Compatibility
	}
	a.applyUpdateCheckResult(state, err)
	return err
}

// applyUpdateCheckResult merges a fresh check result into the cached
// state, persists LastCheckedAt through the guarded writer, and fires
// the state-change emitter. On fetch error, LatestVersion / URL /
// UpdateAvailable from the previous snapshot are preserved (D-04).
func (a *App) applyUpdateCheckResult(newState UpdateState, fetchErr error) {
	prior := UpdateState{}
	if cached := a.updateState.Load(); cached != nil {
		prior = *cached
	}
	merged := UpdateState{
		CurrentVersion:             newState.CurrentVersion,
		InstallerURL:               newState.InstallerURL,
		LastCheckedAt:              newState.LastCheckedAt,
		LastSuccessfulAt:           newState.LastSuccessfulAt,
		DistributionChannel:        newState.DistributionChannel,
		Enabled:                    newState.Enabled,
		UpdateChannel:              newState.UpdateChannel,
		LatestVersion:              newState.LatestVersion,
		LatestReleaseURL:           newState.LatestReleaseURL,
		UpdateAvailable:            newState.UpdateAvailable,
		InterceptorLatestVersion:   newState.InterceptorLatestVersion,
		InterceptorUpdateAvailable: newState.InterceptorUpdateAvailable,
		Compatibility:              newState.Compatibility,
	}
	if fetchErr != nil {
		// Preserve whatever the user previously saw — banner must not
		// flicker on transient outages (D-04).
		merged.LatestVersion = prior.LatestVersion
		merged.LatestReleaseURL = prior.LatestReleaseURL
		merged.InstallerURL = prior.InstallerURL
		merged.UpdateAvailable = prior.UpdateAvailable
		merged.InterceptorLatestVersion = prior.InterceptorLatestVersion
		merged.InterceptorUpdateAvailable = prior.InterceptorUpdateAvailable
		merged.Compatibility = prior.Compatibility
		merged.LastSuccessfulAt = prior.LastSuccessfulAt
		merged.DistributionChannel = prior.DistributionChannel
	}
	if merged.CurrentVersion == "" {
		merged.CurrentVersion = Version
	}
	a.updateState.Store(&merged)

	// Persist LastCheckedAt through the single-writer guarded path so
	// background goroutines never touch saveSettings directly.
	if merged.LastCheckedAt != "" {
		if err := a.persistLastUpdateCheck(merged.LastCheckedAt); err != nil {
			logError("updates: persist last-checked: %v", err)
		}
	}

	visible := publicUpdateState(merged)
	if a.updateStateEmitter != nil {
		a.updateStateEmitter(visible)
	}
	// Phase 11 Plan 02: in-process observer fan-out for tray/notification
	// code. Distinct from the Wails EventsEmit hook so the frontend path
	// and the tray path can evolve independently.
	if a.updateStateObserver != nil {
		a.updateStateObserver(visible)
	}
	// Signal tray refresh so the update-available icon/tooltip and the
	// "Last checked" status row reflect this result. Coalesced via the
	// 1-slot channel (T-9-11) so repeated result emissions never wake
	// the tray more than necessary.
	a.signalTrayRefresh()
}

// syncUpdateEnabledIntoState updates the cached Enabled flag without
// changing any other field. Called on opt-out / within-window no-op
// paths so tray/frontend see toggle changes even when no fetch ran.
func (a *App) syncUpdateEnabledIntoState(enabled bool) {
	prior := UpdateState{}
	if cached := a.updateState.Load(); cached != nil {
		prior = *cached
	}
	if prior.Enabled == enabled {
		return
	}
	prior.Enabled = enabled
	a.updateState.Store(&prior)
	if a.updateStateEmitter != nil {
		a.updateStateEmitter(publicUpdateState(prior))
	}
}

func (a *App) syncUpdateChannelIntoState(channel string) {
	prior := UpdateState{CurrentVersion: Version}
	if cached := a.updateState.Load(); cached != nil {
		prior = *cached
	}
	if prior.UpdateChannel == channel {
		return
	}
	prior.UpdateChannel = channel
	a.updateState.Store(&prior)
	if a.updateStateEmitter != nil {
		a.updateStateEmitter(publicUpdateState(prior))
	}
}

// persistLastUpdateCheck is the App-owned guarded writer for the
// LastUpdateCheck field. Serializes concurrent background callers with
// updateWriteMu, reads the current settings snapshot under the
// settings lock, writes LastUpdateCheck, then delegates to saveSettings
// (the existing atomic-save path). Preserves the single-writer
// invariant documented in settings.go — NO background goroutine may
// call saveSettings directly (11-PATTERNS.md §Seam 1).
func (a *App) persistLastUpdateCheck(ts string) error {
	a.updateWriteMu.Lock()
	defer a.updateWriteMu.Unlock()

	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	a.settings.LastUpdateCheck = ts
	return saveSettings(a.settings)
}

// startUpdateScheduler keeps availability fetches on their 24-hour cadence
// while refreshing local managed-service presentation every minute. Both
// tickers stop with the app's shutdown context.
func (a *App) startUpdateScheduler() {
	a.startUpdateSchedulerWithProjection(publicUpdateState, updateStatusRefreshInterval)
}

func (a *App) startUpdateSchedulerWithProjection(project func(UpdateState) UpdateState, statusInterval time.Duration) {
	if a.updates == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.shutdownCtx)
	a.updateSchedulerStop = cancel
	go func() {
		checkTicker := time.NewTicker(updateCheckInterval)
		defer checkTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-checkTicker.C:
				a.updateSchedulerTick(ctx)
			}
		}
	}()
	go func() {
		statusTicker := time.NewTicker(statusInterval)
		defer statusTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-statusTicker.C:
				a.refreshUpdatePresentation(project)
			}
		}
	}()
}

// Refreshing presentation never overwrites raw cached availability. A fresh
// read of service status can therefore remove or restore only the managed
// system filter without a network check or user-preference write.
func (a *App) refreshUpdatePresentation(project func(UpdateState) UpdateState) {
	if project == nil {
		return
	}
	raw := UpdateState{CurrentVersion: Version}
	if cached := a.updateState.Load(); cached != nil {
		raw = *cached
	}
	visible := project(raw)
	if a.updateStateEmitter != nil {
		a.updateStateEmitter(visible)
	}
	if a.updateStateObserver != nil {
		a.updateStateObserver(visible)
	}
	a.signalTrayRefresh()
}

// handleToastAction dispatches a toast click or button tap to the appropriate
// App binding. Called from the COM activation callback (initToasts) on a
// goroutine — safe to call Wails bindings from here.
//
// args format: URL query string, e.g. "action=open&emailId=<id>"
// Recognised actions: "create-draft", "dismiss", "open" (default: open).
func (a *App) handleToastAction(args string) {
	q, err := url.ParseQuery(args)
	if err != nil {
		logError("toast: bad activation args: %s", safeIDPrefix(args))
		a.showWindow()
		return
	}
	op := q.Get("action")
	id := q.Get("emailId")
	switch op {
	case "create-draft":
		if err := a.CreateDraftForID(id); err != nil {
			logError("toast: CreateDraftForID %s: %v", safeIDPrefix(id), err)
		}
		// clearToastForEmail already called inside CreateDraftForID on success;
		// on failure emitErrorToast already fired. Nothing more to do here.
		a.showWindow()
	case "dismiss":
		// Dismiss is a silent background action (NOTIF-05): no showWindow call.
		// On failure the row remains visible if the user opens the app; the error
		// is not actionable from the notification itself, so we only log it.
		if err := a.DismissEmail(id); err != nil {
			logError("toast: DismissEmail %s: %v", safeIDPrefix(id), err)
			// Intentionally not calling showWindow on dismiss failure —
			// the row will be visible when the user opens the app.
		}
		// clearToastForEmail already called inside DismissEmail on success.
	case "open":
		a.showWindow()
	case "open-update":
		if err := a.OpenUpdateAction(); err != nil {
			logInfo("updates: open action: %v", err)
		}
	default:
		logError("toast: unknown action %q", op)
		a.showWindow()
	}
}
