package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseMinecraftArgs(t *testing.T) {
	// Official / Modrinth / CurseForge launcher: --username and --accessToken present.
	args := []string{
		"javaw.exe", "-Xmx4G",
		"-cp", "libraries/net/minecraft/client.jar",
		"net.minecraft.client.main.Main",
		"--username", "Xqow",
		"--version", "1.21.11",
		"--gameDir", "/home/user/.minecraft",
		"--assetsDir", "/home/user/.minecraft/assets",
		"--uuid", "0123456789abcdef0123456789abcdef",
		"--accessToken", "TOP_SECRET_TOKEN_NEVER_LEAK",
	}
	isMC, name, dirs := parseMinecraftArgs(args)
	if !isMC || name != "Xqow" || len(dirs) != 0 {
		t.Fatalf("official launcher: got isMC=%v name=%q dirs=%v", isMC, name, dirs)
	}

	// Prism / MultiMC wrapper: no --username on argv, natives dir points to instance.
	prism := []string{
		"java",
		"-Djava.library.path=/home/user/PrismLauncher/instances/Survival/natives",
		"-cp", "/home/user/PrismLauncher/jars/NewLaunch.jar",
		"org.prismlauncher.EntryPoint",
	}
	isMC, name, dirs = parseMinecraftArgs(prism)
	if !isMC || name != "" || len(dirs) < 2 {
		t.Fatalf("prism launcher: got isMC=%v name=%q dirs=%v", isMC, name, dirs)
	}

	// Local Minecraft server must NOT be treated as a client.
	serverArgs := []string{"java", "-Xmx4G", "-jar", "paper-1.21.11.jar", "--nogui"}
	if isMC, _, _ := parseMinecraftArgs(serverArgs); isMC {
		t.Fatal("paper server was detected as a Minecraft client")
	}

	// Non-Minecraft Java app must NOT be treated as a client.
	gradle := []string{"java", "-Xmx2G", "org.gradle.launcher.daemon.bootstrap.GradleDaemon"}
	if isMC, _, _ := parseMinecraftArgs(gradle); isMC {
		t.Fatal("gradle daemon was detected as a Minecraft client")
	}
}

func TestReadUserFromLatestLog(t *testing.T) {
	dir := t.TempDir()
	logsDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(logsDir, "latest.log")
	content := "[18:10:01] [main/INFO]: Loading Minecraft 1.21.11 with Fabric Loader\n" +
		"[18:10:03] [Render thread/INFO]: Setting user: PrismPlayer\n" +
		"[18:10:04] [Render thread/INFO]: Backend library: LWJGL\n"
	if err := os.WriteFile(logFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-2 * time.Second)
	if got := readUserFromLatestLog([]string{dir}, started); got != "PrismPlayer" {
		t.Fatalf("expected PrismPlayer, got %q", got)
	}
	// Stale log from before process start must be ignored.
	oldTime := time.Now().Add(-10 * time.Minute)
	os.Chtimes(logFile, oldTime, oldTime)
	if got := readUserFromLatestLog([]string{dir}, time.Now()); got != "" {
		t.Fatalf("stale log should be ignored, got %q", got)
	}
}

func TestSplitWindowsCmdLine(t *testing.T) {
	cmd := `"C:\Program Files\Java\javaw.exe" -Xmx4G "--gameDir" "C:\Users\My User\.minecraft" --username "Steve_1" --accessToken "SECRET"`
	got := splitWindowsCmdLine(cmd)
	want := []string{`C:\Program Files\Java\javaw.exe`, `-Xmx4G`, `--gameDir`, `C:\Users\My User\.minecraft`, `--username`, `Steve_1`, `--accessToken`, `SECRET`}
	if len(got) != len(want) {
		t.Fatalf("len=%d want=%d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("arg %d: got %q want %q", i, got[i], want[i])
		}
	}
}

// TestHelperProcess is a tiny dormant child process used by TestNativeInspectProcess
// to test our real OS command-line reader on Linux, macOS, and Windows in CI.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("IDLE_RELAY_HELPER_PROC") != "1" {
		return
	}
	time.Sleep(15 * time.Second)
}

func TestNativeInspectProcess(t *testing.T) {
	if !localDetectSupported {
		t.Skip("local detection unsupported on this platform")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe,
		"-test.run=^TestHelperProcess$",
		"--",
		"net.minecraft.client.main.Main",
		"--username", "NativeTestPlayer",
		"--version", "1.21.11",
		"--gameDir", t.TempDir(),
		"--accessToken", "SUPER_SECRET_TOKEN_XYZ",
	)
	cmd.Env = append(os.Environ(), "IDLE_RELAY_HELPER_PROC=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()

	var info procInfo
	var ok bool
	for range 20 {
		info, ok = inspectProcess(int32(cmd.Process.Pid))
		if ok && len(info.args) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ok {
		t.Fatal("native inspectProcess failed to read own child process")
	}
	isMC, name, _ := parseMinecraftArgs(info.args)
	if !isMC || name != "NativeTestPlayer" {
		t.Fatalf("expected NativeTestPlayer, got isMC=%v name=%q args=%v", isMC, name, info.args)
	}
	// Verify the secret never surfaces in parsed output.
	if strings.Contains(name, "SECRET") {
		t.Fatal("secret leaked into player name")
	}
}

func TestLocalDetectionOptInOffByDefault(t *testing.T) {
	site := &people{gone: map[string]bool{}}
	server := httptest.NewServer(site)
	defer server.Close()

	folder := t.TempDir()
	cfg, err := loadConfig(folder)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DetectLocal {
		t.Fatal("DetectLocal must be false by default")
	}
	cfg.Site = server.URL
	cfg.Connections = []*Connection{{ID: "id-paul", Token: "Paul", Name: "PC", User: "Paul"}}
	r := newRelay(cfg)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go r.run(ctx)

	// Wait until connected.
	for range 200 {
		if r.status().State == "on" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)

	// When off: no watcher goroutine, no "local" message sent.
	r.mu.Lock()
	watcherRunning := r.localStop != nil
	r.mu.Unlock()
	if watcherRunning {
		t.Fatal("local watcher must not run when DetectLocal is off")
	}
	site.mu.Lock()
	heardWhenOff := strings.Join(site.heard, "\n")
	site.mu.Unlock()
	if strings.Contains(heardWhenOff, `"local"`) {
		t.Fatalf("must not send local messages when off, heard: %s", heardWhenOff)
	}

	// Turn ON via setLocal -> watcher starts and sends ["local", ...].
	delay := 45
	if err := r.setLocal(true, &delay); err != nil {
		t.Fatal(err)
	}
	var gotOn bool
	for range 200 {
		site.mu.Lock()
		all := strings.Join(site.heard, "\n")
		site.mu.Unlock()
		if strings.Contains(all, `["local",[],45]`) {
			gotOn = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !gotOn {
		t.Fatalf("expected local message with delay 45, heard: %v", site.heard)
	}

	// Turn OFF -> watcher stops immediately and sends final clear ["local",[],0,false].
	if err := r.setLocal(false, nil); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	watcherRunning = r.localStop != nil
	r.mu.Unlock()
	if watcherRunning {
		t.Fatal("local watcher must stop immediately when turned off")
	}
	var gotOff bool
	for range 200 {
		site.mu.Lock()
		all := strings.Join(site.heard, "\n")
		site.mu.Unlock()
		if strings.Contains(all, `["local",[],0,false]`) {
			gotOff = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !gotOff {
		t.Fatalf("expected clear local message when turned off, heard: %v", site.heard)
	}
}

func TestUpdateCheckAndAutoOff(t *testing.T) {
	checks := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/latest" {
			checks++
			http.Redirect(w, q, "/tag/v9.0.0", http.StatusFound)
			return
		}
		http.NotFound(w, q)
	}))
	defer server.Close()
	wasRel, wasVer := releases, version
	defer func() { releases, version = wasRel, wasVer }()
	releases, version = server.URL, "2.4.0"

	r := newRelay(&Config{NoUpdates: true, Page: "sec", file: filepath.Join(t.TempDir(), "config.json")})
	// Manual check works even when auto-update is off, and marks state "available" without downloading yet.
	if err := r.check(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	s := r.status()
	if s.Update.State != "available" || s.Update.Newer != "9.0.0" || s.Update.Ready || s.AutoUpdate {
		raw, _ := json.Marshal(s.Update)
		t.Fatalf("unexpected update status: %s auto=%v", raw, s.AutoUpdate)
	}
	if checks != 1 {
		t.Fatalf("expected 1 check, got %d", checks)
	}
}

func TestOnlyServersCount(t *testing.T) {
	for addr, want := range map[string]bool{
		"203.0.113.5:25565": true, "192.168.1.20:25565": true, "[2001:db8::1]:25570": true,
		"203.0.113.5:443": false, "203.0.113.5:80": false, "127.0.0.1:25565": false, "[::1]:4000": false, "[::ffff:127.0.0.1]:4000": false,
	} {
		if got := (gameConn{remote: netip.MustParseAddrPort(addr)}).toServer(); got != want {
			t.Errorf("%s: got %v, want %v", addr, got, want)
		}
	}
	server := gameConn{local: 50000, remote: netip.MustParseAddrPort("203.0.113.5:25565")}
	again := gameConn{local: 50001, remote: server.remote}
	web := gameConn{local: 50002, remote: netip.MustParseAddrPort("203.0.113.9:443")}
	now := time.Now()
	p := &cachedProc{}
	step := func(what string, after time.Duration, first, online, pending bool, conns ...gameConn) {
		t.Helper()
		now = now.Add(after)
		if got := p.connected(now, conns, first); got != pending || p.online != online {
			t.Fatalf("%s: online=%v pending=%v, want %v %v", what, p.online, got, online, pending)
		}
	}
	step("main menu", 0, true, false, false, web)
	step("a ping", localPollEvery, false, false, true, web, server)
	step("another ping", localConfirm, false, false, true, again)
	step("pings over", localConfirm, false, false, false)
	step("joins", localPollEvery, false, false, true, server)
	step("plays", localConfirm, false, true, false, server, web)
	step("pings nothing new while playing", localPollEvery, false, true, false, server, again)
	step("left", localPollEvery, false, false, false, web)
	p = &cachedProc{}
	step("already playing when we start", 0, true, true, false, server)
}

// TestNativeGameConns reads real connections of a real process, this one, on each system.
func TestNativeGameConns(t *testing.T) {
	if !localDetectSupported {
		t.Skip("local detection unsupported on this platform")
	}
	pid := int32(os.Getpid())
	for _, where := range []string{"127.0.0.1:0", "[::1]:0"} {
		l, err := net.Listen("tcp", where)
		if err != nil {
			if where[0] == '[' {
				t.Logf("no IPv6 here: %v", err)
				continue
			}
			t.Fatal(err)
		}
		defer l.Close()
		c, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		want := gameConn{local: uint16(c.LocalAddr().(*net.TCPAddr).Port), remote: netip.MustParseAddrPort(l.Addr().String())}
		has := func() bool {
			found, ok := gameConns([]int32{pid})[pid]
			if !ok {
				t.Fatal("could not read the connections of this process")
			}
			for _, one := range found {
				if one == want {
					return true
				}
			}
			return false
		}
		if !has() {
			t.Fatalf("%v not found in %v", want, gameConns([]int32{pid}))
		}
		c.Close()
		if has() {
			t.Fatalf("%v is still there after closing it", want)
		}
	}
}
