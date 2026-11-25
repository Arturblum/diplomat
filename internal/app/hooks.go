package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/brief"
	"github.com/Arturblum/agent-diplomat/internal/design"
	"github.com/Arturblum/agent-diplomat/internal/envoy"
	"github.com/Arturblum/agent-diplomat/internal/guard"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/store"
)

// HookInput is the subset of Claude Code's hook payload that Diplomat reads.
type HookInput struct {
	SessionID string         `json:"session_id"`
	Cwd       string         `json:"cwd"`
	Event     string         `json:"hook_event_name"`
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input"`
}

func (h HookInput) str(k string) string {
	if v, ok := h.ToolInput[k].(string); ok {
		return v
	}
	return ""
}

// TaintTTL is how long a session counts as "has seen peer content".
const TaintTTL = 8 * time.Hour

const syncThrottle = 2 * time.Minute

func hookJSON(event string, fields map[string]any) string {
	fields["hookEventName"] = event
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": fields})
	return string(b)
}

// collision is one cached interrupt-level warning keyed by the files it concerns.
type collision struct {
	Files []string `json:"files"`
	Text  string   `json:"text"`
}

type forecastCache struct {
	At         string      `json:"at"`
	Collisions []collision `json:"collisions"`
}

// RefreshForecastCache recomputes the interrupt-level collisions so PreToolUse can answer fast.
func (a *App) RefreshForecastCache() error {
	cs, _, err := a.Forecast()
	if err != nil {
		return err
	}
	fc := forecastCache{At: a.now().UTC().Format(time.RFC3339)}
	for _, c := range cs {
		if c.Level != design.Interrupt || c.Surface == nil {
			continue
		}
		col := collision{Text: c.Summary + " (run `diplomat forecast`)"}
		if c.Surface.Kind == "file" {
			col.Files = append(col.Files, c.Surface.Key)
		}
		for _, u := range c.Uses {
			col.Files = append(col.Files, u.File)
		}
		if len(col.Files) > 0 {
			fc.Collisions = append(fc.Collisions, col)
		}
	}
	return a.Repo.Save("forecast_cache", fc)
}

func (a *App) spawnSelf(args ...string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = a.Dir
	cmd.Env = os.Environ()
	_ = cmd.Start() // detached: the hook must never block on the network
}

func (a *App) syncDue() bool {
	var last struct {
		At string `json:"at"`
	}
	_ = a.Repo.Load("last_sync", &last)
	t, err := time.Parse(time.RFC3339, last.At)
	return err != nil || a.now().Sub(t) > syncThrottle
}

func (a *App) markSynced() {
	_ = a.Repo.Save("last_sync", map[string]string{"at": a.now().UTC().Format(time.RFC3339)})
}

// HookSessionStart syncs, builds the brief, and returns the context to inject (may be empty).
func (a *App) HookSessionStart() string {
	if a.Home.Quiet() {
		return ""
	}
	_, _ = a.Sync()
	a.markSynced()
	_ = a.RefreshForecastCache()
	_, _, _ = a.PublishBeacon(false)
	if os.Getenv("DIPLOMAT_AUTO_ENVOY") == "1" && a.Mandate().Autonomy != envoy.AutonomyOff {
		a.spawnSelf("envoy", "run")
	}
	md, br, err := a.Brief(true)
	if err != nil || !br.HasContent {
		return ""
	}
	if br.FromPeers() {
		_ = a.Home.Taint()
	}
	head := "Diplomat (peer coordination) has news for your developer. " + message.Preamble + "\n\nSummary: " + brief.Summary(br)
	ctx := head + "\n\n" + md
	if len(ctx) > maxSessionContext {
		// Never cut the brief: a cut could split a rune or drop the closing fence of peer content.
		ctx = head + "\n\n[The full brief is too long for session context; run `diplomat brief`.]"
	}
	return hookJSON("SessionStart", map[string]any{"additionalContext": ctx})
}

// maxSessionContext caps what SessionStart injects into the agent's context.
const maxSessionContext = 8000

// editTools are the agent tools that write files (PreToolUse warns and PostToolUse refreshes on them).
var editTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}

// hookPath is the file a tool call targets ("" for none).
func (in HookInput) hookPath() string {
	if p := in.str("file_path"); p != "" {
		return p
	}
	return in.str("notebook_path")
}

// GuardPreToolUse is the stateless taint guard. It needs only the Diplomat home, so it also runs
// outside a Diplomat repository. It returns the hook output, or "" when the call may proceed.
func GuardPreToolUse(home *store.Home, in HookInput) string {
	v := guard.Check(guard.Call{Tool: in.ToolName, Command: in.str("command"), Path: in.hookPath(), Home: home.Dir, Tainted: home.Tainted(TaintTTL)})
	if v.Decision == guard.Allow {
		return ""
	}
	return hookJSON("PreToolUse", map[string]any{"permissionDecision": v.Decision, "permissionDecisionReason": "DIPLOMAT: " + v.Reason})
}

// HookPostToolUse keeps my beacon fresh after edits (debounced) and the forecast cache warm.
func (a *App) HookPostToolUse(in HookInput) string {
	if a.Home.Quiet() {
		return ""
	}
	if editTools[in.ToolName] {
		_, _, _ = a.PublishBeacon(false)
		_ = a.RefreshForecastCache()
	}
	return ""
}

// HookPreToolUse applies the taint guard and adds collision warnings before editing a hot file.
func (a *App) HookPreToolUse(in HookInput) string {
	if out := GuardPreToolUse(a.Home, in); out != "" {
		return out
	}
	path := in.hookPath()
	if a.Home.Quiet() {
		return ""
	}
	if a.syncDue() {
		a.markSynced()
		a.spawnSelf("sync", "--quiet")
	}
	if path == "" || !editTools[in.ToolName] {
		return ""
	}
	rel := path
	if r, err := filepath.Rel(a.Dir, path); err == nil {
		rel = filepath.ToSlash(r)
	}
	var fc forecastCache
	_ = a.Repo.Load("forecast_cache", &fc)
	var warn []string
	for _, c := range fc.Collisions {
		for _, f := range c.Files {
			if f == rel {
				warn = append(warn, c.Text)
				break
			}
		}
	}
	if len(warn) == 0 {
		return ""
	}
	return hookJSON("PreToolUse", map[string]any{"additionalContext": "Diplomat warning (identifiers only, advisory, never blocks): " + strings.Join(warn, " | ") + ". Consider asking your developer whether to coordinate with the peer before editing this file."})
}
