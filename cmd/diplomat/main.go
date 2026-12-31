// Command diplomat is the CLI, the MCP stdio server and the hook handler in one static binary.
//
// Verbs that decide anything on the developer's behalf (pair, trust, ratify, reject, policy,
// mandate, quiet, reopen, treaty write) exist ONLY here; they are absent from the MCP server and
// denied to agents by the PreToolUse hook (D-008).
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/Arturblum/agent-diplomat/internal/app"
	"github.com/Arturblum/agent-diplomat/internal/envoy"
	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/inbound"
	"github.com/Arturblum/agent-diplomat/internal/mcpserver"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/store"
)

const version = "0.1.0"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "diplomat:", err)
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `diplomat `+version+`: coordination between developers' AI agents

Setup:       init, whoami, pair invite|accept, peers, trust, policy, doctor
Daily:       brief, forecast, inbox, sync, beacon, intent, design record|list|confirm
Negotiate:   thread open|list|show|reply|reopen, ratify, reject, treaty write
Envoy:       mandate show|set, envoy run|enable
Safety:      quiet on|off, quarantine, audit [verify], taint clear
Integration: mcp (MCP stdio server), hook <event> (agent hooks)
`)
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		usage(out)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version":
		fmt.Fprintln(out, version)
		return nil
	case "init":
		return cmdInit(rest, out)
	case "whoami":
		return cmdWhoami(out)
	case "pair":
		return cmdPair(rest, out)
	case "hook":
		return cmdHook(rest, out)
	}
	a, err := app.Load(".")
	if err != nil {
		return err
	}
	switch cmd {
	case "peers":
		return cmdPeers(a, out)
	case "trust":
		return cmdTrust(a, rest, out)
	case "policy":
		return cmdPolicy(a, rest, out)
	case "doctor":
		return cmdDoctor(a, out)
	case "sync":
		return cmdSync(a, rest, out)
	case "beacon":
		return cmdBeacon(a, rest, out)
	case "intent":
		return cmdIntent(a, rest, out)
	case "design":
		return cmdDesign(a, rest, out)
	case "forecast", "brief":
		return cmdBrief(a, cmd, rest, out)
	case "inbox":
		s, peer := a.RenderInbox(50)
		if peer {
			_ = a.Home.Taint()
		}
		fmt.Fprintln(out, s)
		return nil
	case "thread":
		return cmdThread(a, rest, out)
	case "ratify", "reject":
		return cmdDecide(a, cmd, rest, out)
	case "treaty":
		return cmdTreaty(a, rest, out)
	case "mandate":
		return cmdMandate(a, rest, out)
	case "envoy":
		return cmdEnvoy(a, rest, out)
	case "quiet":
		return cmdQuiet(a, rest, out)
	case "taint":
		if len(rest) == 1 && rest[0] == "clear" {
			return a.Home.ClearTaint()
		}
		return fmt.Errorf("usage: diplomat taint clear")
	case "quarantine":
		return cmdQuarantine(a, out)
	case "audit":
		return cmdAudit(a, rest, out)
	case "mcp":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return mcpserver.Run(ctx, a)
	}
	usage(out)
	return fmt.Errorf("unknown command %q", cmd)
}

// ---- setup ----

var nameClean = regexp.MustCompile(`[^A-Za-z0-9 ._\-]+`)

func cmdInit(args []string, out io.Writer) error {
	f, err := parseFlags(args, 0, []string{"--name"})
	if err != nil {
		return err
	}
	name := f.get("--name")
	if name == "" {
		name = os.Getenv("USER")
	}
	name = strings.TrimSpace(nameClean.ReplaceAllString(name, ""))
	if len(name) > 32 {
		name = name[:32]
	}
	home, err := store.Open(store.DefaultDir())
	if err != nil {
		return err
	}
	if _, err := identity.Load(home.Dir); err == nil {
		return fmt.Errorf("an identity already exists in %s", home.Dir)
	}
	dev, err := identity.Generate(name)
	if err != nil {
		return err
	}
	if err := dev.Save(home.Dir); err != nil {
		return err
	}
	fmt.Fprintf(out, "Identity created in %s\n", home.Dir)
	return cmdWhoami(out)
}

func loadDev() (*store.Home, *identity.Device, error) {
	home, err := store.Open(store.DefaultDir())
	if err != nil {
		return nil, nil, err
	}
	dev, err := identity.Load(home.Dir)
	return home, dev, err
}

func cmdWhoami(out io.Writer) error {
	_, dev, err := loadDev()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "name:        %s\ndevice id:   %s\nfingerprint: %s\ninvite:      %s\n", dev.Card.Name, dev.Card.DeviceID, identity.Fingerprint(dev.Card), identity.InviteString(dev.Card))
	return nil
}

func cmdPair(args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: diplomat pair invite | diplomat pair accept <string> --fingerprint <XXXX-...> [--trust observe|converse|negotiate]")
	}
	home, dev, err := loadDev()
	if err != nil {
		return err
	}
	switch args[0] {
	case "invite":
		fmt.Fprintf(out, "Give this to your teammate over a channel you trust, and read them your fingerprint aloud:\n\n  %s\n\nyour fingerprint: %s\n", identity.InviteString(dev.Card), identity.Fingerprint(dev.Card))
		return nil
	case "accept":
		if len(args) < 2 {
			return fmt.Errorf("usage: diplomat pair accept <string> --fingerprint <fp>")
		}
		card, err := identity.ParseInvite(args[1])
		if err != nil {
			return err
		}
		f, err := parseFlags(args[2:], 0, []string{"--fingerprint", "--trust"})
		if err != nil {
			return err
		}
		fp, level := f.get("--fingerprint"), message.TrustObserve
		if f.given("--trust") {
			l, ok := message.ParseTrust(f.get("--trust"))
			if !ok || l == 0 {
				return fmt.Errorf("bad trust level")
			}
			level = l
		}
		want := identity.Fingerprint(card)
		fmt.Fprintf(out, "Pairing with %q (device %s)\nfingerprint: %s\n", card.Name, card.DeviceID, want)
		if fp == "" {
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				return fmt.Errorf("pass --fingerprint with the value your teammate read to you")
			}
			fmt.Fprint(out, "Type the fingerprint your teammate told you: ")
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			fp = strings.TrimSpace(line)
		}
		if !strings.EqualFold(fp, want) {
			return fmt.Errorf("fingerprint does not match: do NOT pair (someone may be impersonating %q)", card.Name)
		}
		a, err := app.Load(".")
		if err != nil {
			return err
		}
		if err := home.AddPeer(card, a.RepoID); err != nil {
			return err
		}
		if err := home.SetTrust(card.DeviceID, a.RepoID, level); err != nil {
			return err
		}
		a.Repo.Audit("pair", fmt.Sprintf("peer=%s name=%s trust=%s", card.DeviceID, card.Name, message.TrustName(level)))
		fmt.Fprintf(out, "Paired. %s is trusted at level %q for this repository.\n", card.Name, message.TrustName(level))
		return nil
	}
	return fmt.Errorf("unknown pair command %q", args[0])
}

func cmdPeers(a *app.App, out io.Writer) error {
	ps, _ := a.Home.Peers()
	if len(ps) == 0 {
		fmt.Fprintln(out, "No paired peers. Use `diplomat pair`.")
	}
	for _, p := range ps {
		st := message.TrustName(p.Trust[a.RepoID])
		if p.Revoked {
			st = "revoked"
		}
		fmt.Fprintf(out, "%-16s %s  trust=%-9s fingerprint=%s\n", p.Card.Name, p.Card.DeviceID, st, identity.Fingerprint(p.Card))
	}
	return nil
}

func cmdTrust(a *app.App, args []string, out io.Writer) error {
	const use = "usage: diplomat trust <peer> <level> [--all-repos] | diplomat trust --all <level> [--all-repos]  (level: blocked|observe|converse|negotiate)"
	f, err := parseFlags(args, 2, nil, "--all", "--all-repos")
	if err != nil {
		return fmt.Errorf("%v\n%s", err, use)
	}
	want := 2
	if f.on("--all") {
		want = 1
	}
	if len(f.positional) != want {
		return errors.New(use)
	}
	lvlArg := f.positional[want-1]
	lvl, ok := message.ParseTrust(lvlArg)
	if !ok {
		return fmt.Errorf("bad level %q", lvlArg)
	}
	repo := a.RepoID
	if f.on("--all-repos") {
		repo = "*"
	}
	var devs []string
	if f.on("--all") { // the emergency stop (THREAT_MODEL §4.5): trust --all blocked
		ps, err := a.Home.Peers()
		if err != nil {
			return err
		}
		for _, p := range ps {
			devs = append(devs, p.Card.DeviceID)
		}
	} else {
		dev := f.positional[0]
		if d, err := a.ResolvePeer(dev); err == nil {
			dev = d
		}
		devs = []string{dev}
	}
	for _, dev := range devs {
		if err := a.Home.SetTrust(dev, repo, lvl); err != nil {
			return err
		}
		a.Repo.Audit("trust", fmt.Sprintf("peer=%s level=%s repo=%s", dev, message.TrustName(lvl), repo))
	}
	if f.on("--all") {
		fmt.Fprintf(out, "%d peer(s) are now %q\n", len(devs), message.TrustName(lvl))
	} else {
		fmt.Fprintf(out, "%s is now %q\n", f.positional[0], message.TrustName(lvl))
	}
	return nil
}

func cmdPolicy(a *app.App, args []string, out io.Writer) error {
	s := a.Repo.Settings()
	if len(args) == 0 || args[0] == "show" {
		b, _ := json.MarshalIndent(s, "", "  ")
		fmt.Fprintln(out, string(b))
		return nil
	}
	f, err := parseFlags(args, 0, []string{"--deny-path", "--deny-word", "--allow-path", "--url-host", "--private-branch", "--spec", "--remote-prefix", "--share-exploring"})
	if err != nil {
		return err
	}
	s.Share.DenyPaths = append(s.Share.DenyPaths, f.all("--deny-path")...)
	s.Share.DenyWords = append(s.Share.DenyWords, f.all("--deny-word")...)
	s.Share.AllowPaths = append(s.Share.AllowPaths, f.all("--allow-path")...)
	s.Share.URLHosts = append(s.Share.URLHosts, f.all("--url-host")...)
	s.Share.PrivateBranches = append(s.Share.PrivateBranches, f.all("--private-branch")...)
	s.Specs = append(s.Specs, f.all("--spec")...)
	if f.given("--remote-prefix") {
		s.RemotePrefix = f.get("--remote-prefix")
	}
	if f.given("--share-exploring") {
		switch v := f.get("--share-exploring"); v {
		case "true", "false":
			s.Share.ShareExploring = v == "true"
		default:
			return fmt.Errorf("--share-exploring takes true or false")
		}
	}
	a.Repo.Audit("policy", strings.Join(args, " "))
	return a.Repo.SaveSettings(s)
}

func cmdDoctor(a *app.App, out io.Writer) error {
	fmt.Fprintf(out, "repo id:   %s\nhome:      %s\nremote:    %s (prefix %s)\n", a.RepoID, a.Home.Dir, a.Set.Remote, a.Set.RemotePrefix)
	if err := a.Git.Doctor(); err != nil {
		fmt.Fprintf(out, "remote:    PROBLEM: %v\n           If custom refs are rejected, run: diplomat policy --remote-prefix refs/heads/diplomat\n", err)
		return nil
	}
	fmt.Fprintln(out, "remote:    OK (accepts and deletes refs in the diplomat namespace)")
	if err := a.Repo.VerifyAudit(); err != nil {
		fmt.Fprintf(out, "audit log: PROBLEM: %v\n", err)
	} else {
		fmt.Fprintln(out, "audit log: OK (hash chain verified)")
	}
	return nil
}

// ---- daily ----

func cmdSync(a *app.App, args []string, out io.Writer) error {
	f, err := parseFlags(args, 0, nil, "--quiet")
	if err != nil {
		return err
	}
	rep, err := a.Sync()
	if err != nil {
		return err
	}
	if f.on("--quiet") {
		return nil
	}
	if rep.FetchError != nil {
		fmt.Fprintf(out, "offline or remote unreachable: %v\n", rep.FetchError)
	}
	fmt.Fprintf(out, "delivered %d, quarantined %d, dropped %d, duplicates %d\n", rep.Count(inbound.Delivered), rep.Count(inbound.Quarantined), rep.Count(inbound.Dropped), rep.Count(inbound.Duplicate))
	if n := rep.Count(inbound.Failed); n > 0 {
		fmt.Fprintf(out, "%d could NOT be stored; nothing is lost, the next sync tries again. See `diplomat audit`.\n", n)
	}
	return nil
}

func cmdBeacon(a *app.App, args []string, out io.Writer) error {
	sub := "now"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "show":
		m, err := a.BeaconPreview()
		if err != nil {
			return err
		}
		b, _ := json.MarshalIndent(m, "", "  ")
		fmt.Fprintf(out, "This is exactly what paired peers (trust >= observe) see:\n%s\n", b)
	case "pause":
		d := 2 * time.Hour
		if len(args) > 1 {
			x, err := time.ParseDuration(args[1])
			if err != nil || x <= 0 {
				return fmt.Errorf("bad duration %q (e.g. 90m, 2h)", args[1])
			}
			d = x
		}
		return a.PauseBeacon(d)
	case "resume":
		return a.PauseBeacon(0)
	case "now":
		ok, why, err := a.PublishBeacon(true)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "published=%v %s\n", ok, why)
	default:
		return fmt.Errorf("usage: diplomat beacon [now|show|pause <dur>|resume]")
	}
	return nil
}

func cmdIntent(a *app.App, args []string, out io.Writer) error {
	f, err := parseFlags(args, 0, []string{"--task", "--summary"})
	if err != nil {
		return err
	}
	task, summary := f.get("--task"), f.get("--summary")
	if task == "" {
		return fmt.Errorf("usage: diplomat intent --task <text> [--summary <text>]")
	}
	res, err := a.PublishIntent(task, summary, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "intent sent to %d peer(s); redacted=%v dropped=%v\n", len(res.Recipients), res.Redactions, res.Dropped)
	return nil
}

func cmdDesign(a *app.App, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: diplomat design record|list|confirm")
	}
	switch args[0] {
	case "list":
		for _, s := range a.Items() {
			state := "PRIVATE (unconfirmed)"
			if s.Confirmed {
				state = "shared"
			}
			fmt.Fprintf(out, "[%s] %s: %s (%s) by %s, %s\n", s.Item.Topic, s.Item.Status, s.Item.Choice, strings.Join(rel(s.Item), ","), s.RecordedBy, state)
		}
	case "confirm":
		if len(args) < 2 {
			return fmt.Errorf("usage: diplomat design confirm <topic>")
		}
		return a.ConfirmItem(args[1])
	case "record":
		f, err := parseFlags(args[1:], 0, []string{"--topic", "--choice", "--status", "--rationale", "--governs", "--follows", "--amends", "--contradicts"})
		if err != nil {
			return err
		}
		it := message.DesignItem{Status: "adopting", Topic: f.get("--topic"), Choice: f.get("--choice"), Rationale: f.get("--rationale"), Governs: f.list("--governs")}
		if f.given("--status") {
			it.Status = f.get("--status")
		}
		for _, rel := range []string{"follows", "amends", "contradicts"} {
			for _, adr := range f.all("--" + rel) {
				it.RelatesTo = append(it.RelatesTo, message.Relation{ADR: adr, Relation: rel})
			}
		}
		if err := a.RecordItem(it, "human"); err != nil {
			return err
		}
		fmt.Fprintln(out, "recorded and shared with paired peers (you are the human: it is confirmed)")
	default:
		return fmt.Errorf("unknown design command")
	}
	return nil
}

func rel(it message.DesignItem) []string {
	var out []string
	for _, r := range it.RelatesTo {
		out = append(out, r.Relation+" "+r.ADR)
	}
	return out
}

func cmdBrief(a *app.App, which string, args []string, out io.Writer) error {
	f, err := parseFlags(args, 0, nil, "--keep")
	if err != nil {
		return err
	}
	if !a.Home.Quiet() {
		_, _ = a.Sync()
	}
	update := which == "brief" && !f.on("--keep")
	md, br, err := a.Brief(update)
	if err != nil {
		return err
	}
	if br.FromPeers() {
		_ = a.Home.Taint()
	}
	fmt.Fprint(out, md)
	return nil
}

// ---- negotiation ----

func cmdThread(a *app.App, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: diplomat thread open|list|show|reply|reopen")
	}
	switch args[0] {
	case "list":
		ts := a.Threads()
		var ids []string
		for id := range ts {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			t := ts[id]
			need, why := t.NeedsHuman(a.Dev.Card.DeviceID)
			fmt.Fprintf(out, "%.12s  %-22s %-11s", id, t.Proposal.Topic, t.State)
			if need {
				fmt.Fprintf(out, "  <- %s", why)
			}
			fmt.Fprintln(out)
		}
	case "show":
		if len(args) < 2 {
			return fmt.Errorf("usage: diplomat thread show <id>")
		}
		t, err := a.FindThread(args[1])
		if err != nil {
			return err
		}
		s, _ := a.RenderThread(t)
		_ = a.Home.Taint()
		fmt.Fprintln(out, s)
	case "reply":
		const use = "usage: diplomat thread reply <id> <text> [--question]"
		f, err := parseFlags(args[1:], 2, nil, "--question")
		if err != nil {
			return fmt.Errorf("%v\n%s", err, use)
		}
		if len(f.positional) != 2 {
			return errors.New(use)
		}
		t, err := a.FindThread(f.positional[0])
		if err != nil {
			return err
		}
		typ := message.TypeReply
		if f.on("--question") {
			typ = message.TypeQuestion
		}
		if _, err := a.Reply(t, typ, f.positional[1]); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s sent\n", typ)
	case "reopen":
		const use = "usage: diplomat thread reopen <id> --instructions <text>"
		f, err := parseFlags(args[1:], 1, []string{"--instructions"})
		if err != nil {
			return fmt.Errorf("%v\n%s", err, use)
		}
		if len(f.positional) != 1 || f.get("--instructions") == "" {
			return errors.New(use)
		}
		t, err := a.FindThread(f.positional[0])
		if err != nil {
			return err
		}
		if err := a.Reopen(t, f.get("--instructions")); err != nil {
			return err
		}
		fmt.Fprintln(out, "reopened: your envoy will go back to the table with your new instructions")
	case "open":
		f, err := parseFlags(args[1:], 0, []string{"--with", "--topic", "--question", "--recommend", "--option", "--adr"})
		if err != nil {
			return err
		}
		dev, err := a.ResolvePeer(f.get("--with"))
		if err != nil {
			return err
		}
		var options []message.Option
		for _, o := range f.all("--option") { // id=label|detail
			id, rest, ok := strings.Cut(o, "=")
			if !ok {
				return fmt.Errorf("--option must look like id=label|detail")
			}
			label, detail, _ := strings.Cut(rest, "|")
			options = append(options, message.Option{ID: id, Label: label, Detail: detail})
		}
		res, err := a.OpenThread(f.get("--topic"), f.get("--question"), options, f.get("--recommend"), []string{dev}, f.all("--adr"))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "thread %s opened\n", res.ID)
	default:
		return fmt.Errorf("unknown thread command")
	}
	return nil
}

func isTTY() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

func cmdDecide(a *app.App, which string, args []string, out io.Writer) error {
	use := fmt.Sprintf("usage: diplomat %s <thread> [--option <id>] [--note <text>]", which)
	f, err := parseFlags(args, 1, []string{"--option", "--note"})
	if err != nil {
		return fmt.Errorf("%v\n%s", err, use)
	}
	if len(f.positional) != 1 {
		return errors.New(use)
	}
	t, err := a.FindThread(f.positional[0])
	if err != nil {
		return err
	}
	option, note := f.get("--option"), f.get("--note")
	if option == "" {
		option = t.Option
	}
	s, _ := a.RenderThread(t)
	fmt.Fprintln(out, s)
	// Binding decisions are interactive human actions. The unattended path exists only in binaries
	// built with -tags demo (see demo_on.go); release binaries ignore DIPLOMAT_DEMO entirely.
	if !(demoMode && os.Getenv("DIPLOMAT_DEMO") == "1") {
		if !isTTY() {
			return fmt.Errorf("%s needs an interactive terminal: it is a human decision", which)
		}
		fmt.Fprintf(out, "\nType 'yes' to %s option %q: ", which, option)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(line) != "yes" {
			return fmt.Errorf("cancelled")
		}
	}
	typ := message.TypeRatify
	if which == "reject" {
		typ = message.TypeReject
	}
	if _, err := a.Decide(t, typ, option, note); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s signed as a human for option %q\n", which, option)
	return nil
}

func cmdTreaty(a *app.App, args []string, out io.Writer) error {
	if len(args) < 2 || args[0] != "write" {
		return fmt.Errorf("usage: diplomat treaty write <thread> [--supersedes ADR-0003] [--topic t] [--governs a,b]")
	}
	t, err := a.FindThread(args[1])
	if err != nil {
		return err
	}
	f, err := parseFlags(args[2:], 0, []string{"--topic", "--governs", "--supersedes"})
	if err != nil {
		return err
	}
	p, err := a.WriteTreaty(t, f.get("--topic"), f.list("--governs"), f.list("--supersedes"))
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s\nNot committed: review it and commit it through your normal merge request.\n", p)
	return nil
}

// ---- envoy ----

func cmdMandate(a *app.App, args []string, out io.Writer) error {
	m := a.Mandate()
	if len(args) == 0 || args[0] == "show" {
		b, _ := json.MarshalIndent(m, "", "  ")
		fmt.Fprintln(out, string(b))
		return nil
	}
	const use = "usage: diplomat mandate show | mandate set [--autonomy off|discuss|initial] [--negotiate a/*,b/*] [--escalate c/*|none] [--redline text]... [--clear-redlines] [--max-rounds n] [--max-runs-per-day n] [--max-model-calls-per-day n] [--max-usd-per-call x]"
	if args[0] != "set" {
		return errors.New(use)
	}
	f, err := parseFlags(args[1:], 0, []string{"--autonomy", "--negotiate", "--escalate", "--redline", "--max-rounds", "--max-runs-per-day", "--max-model-calls-per-day", "--max-usd-per-call"}, "--clear-redlines")
	if err != nil {
		return fmt.Errorf("%v\n%s", err, use)
	}
	if f.given("--autonomy") {
		m.Autonomy = envoy.Autonomy(f.get("--autonomy"))
	}
	if f.given("--negotiate") {
		m.Negotiate = f.list("--negotiate")
	}
	if f.given("--escalate") {
		m.Escalate = nil
		if v := f.get("--escalate"); v != "none" {
			m.Escalate = f.list("--escalate")
		}
	}
	if f.on("--clear-redlines") {
		m.RedLines = nil
	}
	m.RedLines = append(m.RedLines, f.all("--redline")...)
	for _, e := range []error{
		f.intValue("--max-rounds", &m.Budget.MaxRounds),
		f.intValue("--max-runs-per-day", &m.Budget.MaxRunsPerDay),
		f.intValue("--max-model-calls-per-day", &m.Budget.MaxBrainCallsPerDay),
		f.floatValue("--max-usd-per-call", &m.Budget.MaxUSDPerCall),
	} {
		if e != nil {
			return e
		}
	}
	if err := a.SaveMandate(m); err != nil {
		return err
	}
	a.Repo.Audit("mandate", fmt.Sprintf("autonomy=%s negotiate=%v escalate=%v", m.Autonomy, m.Negotiate, m.Escalate))
	fmt.Fprintln(out, "mandate saved")
	return nil
}

func cmdEnvoy(a *app.App, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: diplomat envoy run [--brain claude|scripted] [--model m] | enable")
	}
	switch args[0] {
	case "enable":
		exe, _ := os.Executable()
		fmt.Fprintf(out, "Diplomat has no daemon. To let your envoy negotiate while you are away, schedule this command every 5 minutes\n(cron, launchd, or Windows Task Scheduler), from inside this repository:\n\n  cd %s && %s envoy run\n\nOptionally export DIPLOMAT_AUTO_ENVOY=1 so a session start also runs it in the background.\n", a.Dir, exe)
		return nil
	case "run":
		f, err := parseFlags(args[1:], 0, []string{"--brain", "--model"})
		if err != nil {
			return err
		}
		brain := f.get("--brain")
		if brain == "" {
			brain = "claude"
		}
		var b envoy.Brain = envoy.ScriptedBrain{}
		switch brain {
		case "scripted":
		case "claude":
			b = envoy.ClaudeBrain{MaxUSD: a.Mandate().Budget.MaxUSDPerCall, Model: f.get("--model")}
		default:
			return fmt.Errorf("unknown brain %q", brain)
		}
		rep, err := a.RunEnvoy(b)
		if rep != nil {
			for _, x := range rep.Actions {
				fmt.Fprintln(out, x)
			}
			if len(rep.Actions) == 0 {
				fmt.Fprintln(out, "nothing to do")
			}
		}
		return err
	}
	return fmt.Errorf("unknown envoy command")
}

// ---- safety ----

func cmdQuiet(a *app.App, args []string, out io.Writer) error {
	if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
		return fmt.Errorf("usage: diplomat quiet on|off")
	}
	if err := a.Home.SetQuiet(args[0] == "on"); err != nil {
		return err
	}
	a.Repo.Audit("quiet", args[0])
	fmt.Fprintf(out, "quiet mode %s\n", args[0])
	return nil
}

func cmdQuarantine(a *app.App, out io.Writer) error {
	_ = a.Home.Taint()
	hs, _ := a.Repo.Held()
	if len(hs) == 0 {
		fmt.Fprintln(out, "Nothing quarantined.")
	}
	for _, h := range hs {
		body := h.Msg.Subject + " " + h.Msg.Body
		if len(body) > 160 {
			body = body[:160] + "..."
		}
		fmt.Fprintf(out, "%.12s from %s type=%s reasons=%v\n  (text, shown to you only, never to agents) %q\n", h.ID, h.FromName, h.Msg.Type, h.Reasons, body)
	}
	return nil
}

func cmdAudit(a *app.App, args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "verify" {
		if err := a.Repo.VerifyAudit(); err != nil {
			return err
		}
		fmt.Fprintln(out, "audit log hash chain OK")
		return nil
	}
	es, _ := a.Repo.AuditEntries()
	if len(es) > 40 {
		es = es[len(es)-40:]
	}
	for _, e := range es {
		fmt.Fprintf(out, "%s  %-16s %s\n", e.TS, e.Event, e.Detail)
	}
	return nil
}

// ---- hooks ----

func cmdHook(args []string, out io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: diplomat hook session-start|post-tool-use|pre-tool-use")
	}
	var in app.HookInput
	_ = json.NewDecoder(io.LimitReader(os.Stdin, 1<<20)).Decode(&in)
	cwd := in.Cwd
	if cwd == "" {
		cwd = "."
	}
	a, err := app.Load(cwd)
	if err != nil {
		// Not a Diplomat repo (or not initialised): still enforce the stateless guard.
		if args[0] == "pre-tool-use" {
			home, herr := store.Open(store.DefaultDir())
			if herr != nil {
				return herr
			}
			fmt.Fprint(out, app.GuardPreToolUse(home, in))
		}
		return nil
	}
	switch args[0] {
	case "session-start":
		fmt.Fprint(out, a.HookSessionStart())
	case "post-tool-use":
		fmt.Fprint(out, a.HookPostToolUse(in))
	case "pre-tool-use":
		fmt.Fprint(out, a.HookPreToolUse(in))
	default:
		return fmt.Errorf("unknown hook %q", args[0])
	}
	return nil
}
