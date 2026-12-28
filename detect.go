package main

// Opt-in local Minecraft Java detection.
// When Config.DetectLocal is false (the default), nothing in this file runs: no goroutines,
// no timers, no OS process queries, and no extra messages to IdleClient.
// When turned on, it checks only Java processes owned by the current user using native OS APIs,
// extracts only the Minecraft player name (never access tokens or passwords), and caches each
// PID so steady-state CPU and memory use stay near zero.
// An open game alone does not count: the player is reported only while the game holds a
// connection to a server. Main menu, singleplayer and pings of the server list do not count.

import (
	"bufio"
	"context"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	defaultLocalDelay = 60
	maxLocalDelay     = 1800
	localPollEvery    = 3 * time.Second
	localConfirm      = 1500 * time.Millisecond // a ping of the server list is over by then; IdleClient retries 5 s after a kick at the earliest
	maxLogBytes       = 64 * 1024
	maxLogWait        = 60 * time.Second
)

// localPlayer is one locally running Minecraft account. Only edition and player name leave this PC.
type localPlayer struct {
	Kind string `json:"kind"` // "java"
	Name string `json:"name"`
}

// localStatus is what the IdleRelay window shows about local detection.
type localStatus struct {
	On        bool          `json:"on"`
	Delay     int           `json:"delay"`
	Players   []localPlayer `json:"players"`
	Supported bool          `json:"supported"`
}

// javaProc is a candidate Java process owned by the current user.
type javaProc struct {
	pid   int32
	start int64 // opaque start timestamp (unix seconds or OS ticks) to avoid PID reuse
}

// procInfo is what the OS reader returns for a single candidate process.
// Raw command-line buffers are zeroed by the platform reader right after splitting.
type procInfo struct {
	args      []string
	cwd       string
	startedAt time.Time
}

// gameConn is one established TCP connection of a game.
type gameConn struct {
	local  uint16 // port on this computer, to tell two connections to the same server apart
	remote netip.AddrPort
}

// toServer says whether this can be a Minecraft server. Games also talk to websites (sign-in,
// skins, Realms, mods) and to programs on this computer.
func (c gameConn) toServer() bool {
	ip, port := c.remote.Addr().Unmap(), c.remote.Port()
	return ip.IsValid() && !ip.IsLoopback() && !ip.IsUnspecified() && port != 0 && port != 80 && port != 443
}

type cachedProc struct {
	start     int64
	isMC      bool
	name      string
	gameDirs  []string
	startedAt time.Time
	firstSeen time.Time
	resolved  bool
	conns     map[gameConn]time.Time // connections to servers, and when each was first seen
	online    bool
}

// connected takes in the current connections. online: one of them has lasted long enough to be
// a game and not a ping. pending: one is still too new to tell.
func (p *cachedProc) connected(now time.Time, found []gameConn, first bool) (pending bool) {
	conns := map[gameConn]time.Time{}
	p.online = false
	for _, c := range found {
		if !c.toServer() {
			continue
		}
		since, known := p.conns[c]
		if !known {
			since = now
			if first {
				since = now.Add(-localConfirm) // was there before we looked: IdleClient must not rejoin meanwhile
			}
		}
		conns[c] = since
		if now.Sub(since) >= localConfirm {
			p.online = true
		} else {
			pending = true
		}
	}
	p.conns = conns
	return pending && !p.online
}

type localScanner struct {
	cache   map[int32]*cachedProc
	looked  bool // the first scan is over
	pending bool // look again soon: a connection may be a ping or a game
}

func newLocalScanner() *localScanner {
	return &localScanner{cache: map[int32]*cachedProc{}}
}

func (s *localScanner) scan() []localPlayer {
	procs := listJavaProcs()
	alive := make(map[int32]bool, len(procs))
	now := time.Now()
	var games []int32

	for _, p := range procs {
		alive[p.pid] = true
		entry := s.cache[p.pid]
		if entry == nil || (p.start != 0 && entry.start != p.start) {
			info, ok := inspectProcess(p.pid)
			if !ok {
				continue
			}
			isMC, name, dirs := parseMinecraftArgs(info.args)
			// Zero out args strings references promptly so nothing lingers in memory.
			clear(info.args)
			if info.cwd != "" && isMC && name == "" {
				dirs = appendUnique(dirs, info.cwd)
			}
			entry = &cachedProc{
				start:     p.start,
				isMC:      isMC,
				name:      name,
				gameDirs:  dirs,
				startedAt: info.startedAt,
				firstSeen: now,
				resolved:  !isMC || name != "",
			}
			s.cache[p.pid] = entry
		}
		if entry.isMC && !entry.resolved {
			if name := readUserFromLatestLog(entry.gameDirs, entry.startedAt); name != "" {
				entry.name = name
				entry.resolved = true
			} else if now.Sub(entry.firstSeen) > maxLogWait {
				entry.resolved = true // stop polling latest.log for an unrecognized wrapper
			}
		}
		if entry.isMC && entry.name != "" {
			games = append(games, p.pid)
		}
	}

	s.pending = false
	seen := map[string]localPlayer{}
	if len(games) > 0 {
		conns := gameConns(games)
		for _, pid := range games {
			entry := s.cache[pid]
			// Without an answer from the system, what we knew last still holds.
			if found, ok := conns[pid]; ok && entry.connected(now, found, !s.looked) {
				s.pending = true
			}
			if !entry.online {
				continue
			}
			key := "java:" + strings.ToLower(entry.name)
			if _, exists := seen[key]; !exists {
				seen[key] = localPlayer{Kind: "java", Name: entry.name}
			}
		}
	}
	s.looked = true

	for pid := range s.cache {
		if !alive[pid] {
			delete(s.cache, pid)
		}
	}

	out := make([]localPlayer, 0, len(seen))
	for _, p := range seen {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// parseMinecraftArgs checks whether a Java command line belongs to a Minecraft Java client
// and extracts ONLY the player username (if present) and candidate game directories (for
// launchers like Prism/MultiMC that pass the player name via stdin instead of argv).
// --accessToken and similar secret arguments are explicitly skipped and never returned.
func parseMinecraftArgs(args []string) (isMC bool, username string, gameDirs []string) {
	if len(args) == 0 {
		return false, "", nil
	}
	var hasClientClass, hasMCFlag, hasServerMarker bool
	var gameDir, nativesDir string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		lower := strings.ToLower(arg)

		// Explicitly skip secret flags and their values without reading or retaining them.
		if lower == "--accesstoken" || lower == "--session" || lower == "--sessionid" {
			i++
			continue
		}
		if strings.HasPrefix(lower, "--accesstoken=") || strings.HasPrefix(lower, "-dminecraft.api.accesstoken=") {
			continue
		}

		// Reject local Minecraft servers and proxies.
		if lower == "--nogui" || lower == "nogui" ||
			strings.Contains(lower, "net.minecraft.server") ||
			strings.Contains(lower, "knotserver") ||
			strings.Contains(lower, "forgeserver") ||
			strings.Contains(lower, "neoforgeserver") ||
			strings.Contains(lower, "fabric-server-launch") ||
			isServerJar(lower) {
			hasServerMarker = true
		}

		// Extract --username (supports "--username Name" and "--username=Name").
		if lower == "--username" && i+1 < len(args) {
			i++
			if validPlayerName(args[i]) {
				username = strings.TrimSpace(args[i])
			}
			continue
		}
		if strings.HasPrefix(lower, "--username=") {
			val := arg[len("--username="):]
			if validPlayerName(val) {
				username = strings.TrimSpace(val)
			}
			continue
		}

		// Extract --gameDir for latest.log fallback (wrappers without --username).
		if lower == "--gamedir" && i+1 < len(args) {
			i++
			gameDir = args[i]
			hasMCFlag = true
			continue
		}
		if strings.HasPrefix(lower, "--gamedir=") {
			gameDir = arg[len("--gamedir="):]
			hasMCFlag = true
			continue
		}

		// Prism Launcher / MultiMC put -Djava.library.path=<instance>/natives on the command line.
		if strings.HasPrefix(lower, "-djava.library.path=") {
			nativesDir = arg[len("-Djava.library.path="):]
		}

		// Standard Minecraft client flags.
		switch lower {
		case "--assetsdir", "--assetindex", "--uuid", "--usertype", "--versiontype", "--clientid", "--xuid":
			hasMCFlag = true
		case "--launchtarget":
			if i+1 < len(args) {
				target := strings.ToLower(args[i+1])
				if strings.Contains(target, "client") {
					hasClientClass = true
				} else if strings.Contains(target, "server") {
					hasServerMarker = true
				}
			}
		}

		// Known Minecraft client entry points and launchers.
		if strings.Contains(lower, "net.minecraft.client.main.main") ||
			strings.Contains(lower, "org.prismlauncher.entrypoint") ||
			strings.Contains(lower, "org.multimc.entrypoint") ||
			strings.Contains(lower, "org.polymc.entrypoint") ||
			strings.Contains(lower, "net.fabricmc.loader.impl.launch.knot.knotclient") ||
			strings.Contains(lower, "com.moonsworth.lunar") ||
			strings.Contains(lower, "net.badlion") ||
			strings.Contains(lower, "net.digitalingot.feather") ||
			strings.Contains(lower, "net.labymod") ||
			strings.Contains(lower, "net.minecraft.launchwrapper.launch") {
			hasClientClass = true
		}
	}

	if hasServerMarker {
		return false, "", nil
	}
	isMC = hasClientClass || (username != "" && hasMCFlag)
	if !isMC {
		return false, "", nil
	}
	if username != "" {
		return true, username, nil
	}
	if gameDir != "" {
		gameDirs = appendUnique(gameDirs, gameDir)
	}
	if nativesDir != "" {
		// In Prism/MultiMC, nativesDir is typically <instance>/natives; the game dir is <instance>/minecraft or <instance>/.minecraft.
		clean := filepath.Clean(nativesDir)
		parent := filepath.Dir(clean)
		if strings.EqualFold(filepath.Base(clean), "natives") && parent != "" && parent != "." {
			gameDirs = appendUnique(gameDirs, filepath.Join(parent, "minecraft"))
			gameDirs = appendUnique(gameDirs, filepath.Join(parent, ".minecraft"))
		}
	}
	return true, "", gameDirs
}

func isServerJar(lowerArg string) bool {
	base := filepath.Base(strings.ReplaceAll(lowerArg, "\\", "/"))
	if !strings.HasSuffix(base, ".jar") {
		return false
	}
	for _, prefix := range []string{"server", "paper", "purpur", "spigot", "craftbukkit", "velocity", "bungeecord", "waterfall", "folia", "pufferfish", "minecraft_server"} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return false
}

// validPlayerName accepts standard Minecraft player names (and refuses placeholders like ${auth_player_name}).
func validPlayerName(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 1 || len(s) > 32 {
		return false
	}
	if strings.Contains(s, "${") || strings.Contains(s, "}") {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func appendUnique(list []string, item string) []string {
	if item == "" || slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}

// readUserFromLatestLog reads only the beginning of Minecraft's own plain-text logs/latest.log
// to find the standard "Setting user: <PlayerName>" line logged at client startup.
// Used ONLY for launchers (such as Prism Launcher / MultiMC) that do not pass --username on the command line.
func readUserFromLatestLog(dirs []string, startedAt time.Time) string {
	for _, dir := range dirs {
		path := filepath.Join(dir, "logs", "latest.log")
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		// Never read a stale log from a previous Minecraft session.
		if !startedAt.IsZero() && info.ModTime().Before(startedAt.Add(-5*time.Second)) {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		name := scanSettingUser(io.LimitReader(f, maxLogBytes))
		f.Close()
		if name != "" {
			return name
		}
	}
	return ""
}

func scanSettingUser(r io.Reader) string {
	scanner := bufio.NewScanner(r)
	const marker = "Setting user: "
	for scanner.Scan() {
		line := scanner.Text()
		idx := strings.Index(line, marker)
		if idx < 0 {
			continue
		}
		// Ensure it's a standard Minecraft log line, not chat output.
		prefix := line[:idx]
		if !strings.Contains(prefix, "INFO") && !strings.HasSuffix(prefix, "]: ") {
			continue
		}
		candidate := strings.TrimSpace(line[idx+len(marker):])
		if validPlayerName(candidate) {
			return candidate
		}
	}
	return ""
}

// splitWindowsCmdLine splits a Windows command line string into argv tokens following
// Microsoft's CommandLineToArgvW quoting rules, in pure Go without spawning anything.
func splitWindowsCmdLine(cmd string) []string {
	var args []string
	i, n := 0, len(cmd)
	for i < n {
		for i < n && (cmd[i] == ' ' || cmd[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		var b strings.Builder
		inQuote := false
		for i < n {
			c := cmd[i]
			if !inQuote && (c == ' ' || c == '\t') {
				break
			}
			if c == '\\' {
				slashes := 0
				for i < n && cmd[i] == '\\' {
					slashes++
					i++
				}
				if i < n && cmd[i] == '"' {
					for range slashes / 2 {
						b.WriteByte('\\')
					}
					if slashes%2 == 1 {
						b.WriteByte('"')
						i++
					} else {
						inQuote = !inQuote
						i++
					}
				} else {
					for range slashes {
						b.WriteByte('\\')
					}
				}
				continue
			}
			if c == '"' {
				if inQuote && i+1 < n && cmd[i+1] == '"' {
					b.WriteByte('"')
					i += 2
				} else {
					inQuote = !inQuote
					i++
				}
				continue
			}
			b.WriteByte(c)
			i++
		}
		args = append(args, b.String())
	}
	return args
}

func (c *Config) localDelaySeconds() int {
	if c.LocalDelay == nil {
		return defaultLocalDelay
	}
	return clampLocalDelay(*c.LocalDelay)
}

func clampLocalDelay(seconds int) int {
	if seconds < 0 {
		return 0
	}
	if seconds > maxLocalDelay {
		return maxLocalDelay
	}
	return seconds
}

// startLocalLocked starts the detection goroutine ONLY when Config.DetectLocal is true.
// Caller holds r.mu.
func (r *Relay) startLocalLocked() {
	if !r.config.DetectLocal || !localDetectSupported || r.ctx == nil || r.localStop != nil {
		return
	}
	ctx, stop := context.WithCancel(r.ctx)
	r.localStop = stop
	go r.watchLocal(ctx)
}

// stopLocalLocked stops any running detection goroutine immediately. Caller holds r.mu.
func (r *Relay) stopLocalLocked() {
	if r.localStop != nil {
		r.localStop()
		r.localStop = nil
	}
	r.localPlayers = nil
}

// watchLocal runs ONLY while local detection is turned on.
func (r *Relay) watchLocal(ctx context.Context) {
	scanner := newLocalScanner()
	update := func(force bool) {
		found := scanner.scan()
		r.mu.Lock()
		if ctx.Err() != nil || !r.config.DetectLocal {
			r.mu.Unlock()
			return
		}
		changed := force || !slices.Equal(r.localPlayers, found)
		if !changed {
			r.mu.Unlock()
			return
		}
		r.localPlayers = found
		delay := r.config.localDelaySeconds()
		lines := r.activeLinesLocked()
		r.touch()
		r.mu.Unlock()
		msg := []any{"local", found, delay}
		for _, l := range lines {
			go l.send(msg)
		}
	}
	update(true)
	next := func() time.Duration {
		if scanner.pending {
			return localConfirm
		}
		return localPollEvery
	}
	tick := time.NewTimer(next())
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			update(false)
			tick.Reset(next())
		}
	}
}

func (r *Relay) activeLinesLocked() []*line {
	var lines []*line
	for _, k := range r.links {
		if k.line != nil {
			lines = append(lines, k.line)
		}
	}
	return lines
}

// setLocal updates the opt-in local Minecraft detection setting and optional delay (seconds).
func (r *Relay) setLocal(on bool, delay *int) error {
	r.mu.Lock()
	wasOn := r.config.DetectLocal
	if delay != nil {
		clamped := clampLocalDelay(*delay)
		r.config.LocalDelay = &clamped
	}
	r.config.DetectLocal = on
	err := r.config.save()
	lines := r.activeLinesLocked()
	var notify []any
	if on {
		if !wasOn {
			r.noted("Local Minecraft detection turned on.")
		}
		if r.localStop == nil {
			r.startLocalLocked()
		} else if delay != nil {
			// Already running; send the updated delay right away.
			players := append([]localPlayer{}, r.localPlayers...)
			notify = []any{"local", players, r.config.localDelaySeconds()}
		}
	} else {
		r.stopLocalLocked()
		if wasOn {
			r.noted("Local Minecraft detection turned off.")
			// Tell connected IdleClient links once to clear any local-play holds immediately.
			notify = []any{"local", []localPlayer{}, 0, false}
		}
	}
	r.touch()
	r.mu.Unlock()
	if notify != nil {
		for _, l := range lines {
			go l.send(notify)
		}
	}
	return err
}
