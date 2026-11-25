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
	"github.com/Arturblum/agent-diplomat/internal/guard"
	"github.com/Arturblum/agent-diplomat/internal/message"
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
	_, _, _ = a.PublishBeaconQuiet()
	if os.Getenv("DIPLOMAT_AUTO_ENVOY") == "1" && a.Mandate().Autonomy != "off" {
		a.spawnSelf("envoy", "run")
	}
	md, br, err := a.Brief(true)
	if err != nil || !br.HasContent {
		return ""
	}
	_ = a.Home.Taint()
	ctx := "Diplomat (peer coordination) has news for your developer. " + message.Preamble + "\n\nSummary: " + brief.Summary(br) + "\n\n" + md
	if len(ctx) > 8000 {
		ctx = ctx[:8000] + "\n[truncated; run `diplomat brief`]"
	}
	return hookJSON("SessionStart", map[string]any{"additionalContext": ctx})
}

// PublishBeaconQuiet publishes the beacon and swallows the "why not" detail.
func (a *App) PublishBeaconQuiet() (bool, string, error) { return a.PublishBeacon(false) }

// HookPostToolUse keeps my beacon fresh after edits (debounced) and the forecast cache warm.
func (a *App) HookPostToolUse(in HookInput) string {
	if a.Home.Quiet() {
		return ""
	}
	switch in.ToolName {
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		_, _, _ = a.PublishBeacon(false)
		_ = a.RefreshForecastCache()
	}
	return ""
}

// HookPreToolUse applies the taint guard and adds collision warnings before editing a hot file.
func (a *App) HookPreToolUse(in HookInput) string {
	path := in.str("file_path")
	if path == "" {
		path = in.str("notebook_path")
	}
	v := guard.Check(guard.Call{Tool: in.ToolName, Command: in.str("command"), Path: path, Home: a.Home.Dir, Tainted: a.Home.Tainted(TaintTTL)})
	if v.Decision != guard.Allow {
		return hookJSON("PreToolUse", map[string]any{"permissionDecision": v.Decision, "permissionDecisionReason": "DIPLOMAT: " + v.Reason})
	}
	if a.Home.Quiet() {
		return ""
	}
	if a.syncDue() {
		a.markSynced()
		a.spawnSelf("sync", "--quiet")
	}
	if path == "" || (in.ToolName != "Edit" && in.ToolName != "Write" && in.ToolName != "MultiEdit") {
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
