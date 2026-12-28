// IdleRelay lets your own IdleClient accounts join Minecraft servers from your home internet connection, and nothing else. See README.md.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

var version = "development"

const usual = "https://idle.xfirebox.net"

// Config is the only file this program writes: config.json in the folder for settings of your user, readable only by you.
type Config struct {
	Site        string        `json:"site"`
	Connections []*Connection `json:"connections"`
	Paused      bool          `json:"paused"`
	NoUpdates   bool          `json:"noUpdates,omitempty"`   // off when the user turned updating off
	DetectLocal bool          `json:"detectLocal,omitempty"` // opt-in local Minecraft Java detection, off by default
	LocalDelay  *int          `json:"localDelay,omitempty"`  // seconds to wait after leaving the server (nil = 60)
	Page        string        `json:"page"`                  // the secret in the address of the page on this computer
	Token       string        `json:"token,omitempty"`       // Token and Name: the only connection, from versions before 2.1
	Name        string        `json:"name,omitempty"`
	file        string
}

// Connection is what one code from the website became.
type Connection struct {
	ID    string `json:"id"`    // which one it is on the website
	Token string `json:"token"` // lets this computer act as this connection, nothing more
	Name  string `json:"name"`
	User  string `json:"user"` // whose it is on IdleClient
}

func loadConfig(folder string) (*Config, error) {
	if folder == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		folder = filepath.Join(base, "idle-relay")
	}
	c := &Config{file: filepath.Join(folder, "config.json")}
	if data, err := os.ReadFile(c.file); err == nil {
		if err := json.Unmarshal(data, c); err != nil {
			return nil, fmt.Errorf("%s is damaged. Delete it and connect again", c.file)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if c.Token != "" {
		c.Connections = append(c.Connections, &Connection{Token: c.Token, Name: c.Name})
	}
	c.Token, c.Name = "", ""
	if c.Site == "" {
		c.Site = usual
	}
	if c.Page == "" {
		secret := make([]byte, 24)
		rand.Read(secret)
		c.Page = base64.RawURLEncoding.EncodeToString(secret)
	}
	return c, c.save()
}

func (c *Config) save() error {
	if err := os.MkdirAll(filepath.Dir(c.file), 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(c.file+".new", data, 0o600); err != nil {
		return err
	}
	return os.Rename(c.file+".new", c.file)
}

// Windows and macOS only talk to a window from the first thread of a program.
func init() { runtime.LockOSThread() }

func main() {
	headless := flag.Bool("headless", false, "no window: for servers and a Raspberry Pi")
	code := flag.String("code", "", "a code from the website, to connect this computer; one of somebody else comes on top")
	quiet := flag.Bool("background", false, "start in the tray, without opening the window")
	site := flag.String("site", "", "another website than "+usual)
	folder := flag.String("config", "", "another folder for the settings")
	pause := flag.Bool("pause", false, "start paused; without it a pause from before stays")
	resume := flag.Bool("resume", false, "end a pause from before")
	show := flag.Bool("version", false, "show the version")
	setUp := flag.Bool("install", false, "install it for your user, so it is found like any other program")
	remove := flag.Bool("uninstall", false, "remove it from this computer again")
	updated := flag.Bool("updated", false, "this start follows an update or an installation")
	portable := flag.Bool("portable", false, "run from where it is, without installing")
	flag.StringVar(&releases, "updates", releases, "where new versions come from")
	flag.Parse()
	if *show {
		fmt.Println(version)
		return
	}
	log.SetFlags(log.Ldate | log.Ltime)
	plain := !*setUp && !*remove && !*headless && *code == "" && !*updated
	if plain && forwardToInstalled(os.Args[1:]) {
		return
	}
	// Also right after an update, so that copies from before this get installed too.
	if !*portable && !*setUp && !*remove && !*headless && *code == "" && installItself(os.Args[1:]) {
		return
	}
	hasTray = hasTray && !*headless
	config, err := loadConfig(*folder)
	if err != nil {
		fatal(err)
	}
	if *site != "" {
		config.Site = *site
	}
	if *pause || *resume {
		config.Paused = *pause
	}
	if *remove {
		uninstall(config)
		return
	}
	relay := newRelay(config)
	if *code != "" {
		if err := relay.pair(*code); err != nil {
			fatal(err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	relay.quit = stop
	tidy()
	if *setUp {
		program, err := install()
		if err != nil {
			fatal(err)
		}
		log.Print("Installed: " + program)
		return
	}
	keepRegistered()
	// What the program that takes over gets: the same settings, and nothing that only counts once.
	again := []string{}
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config", "site", "updates", "headless", "portable":
			again = append(again, "-"+f.Name+"="+f.Value.String())
		}
	})
	if *headless {
		if len(config.Connections) == 0 {
			log.Fatal("Add a connection on IdleClient, then start this once with -headless -code AAAAA-AAAAA")
		}
		if config.Paused {
			log.Print("Paused. Start it with -resume to go on.")
		}
		go relay.updates(ctx, func() bool { return false })
		relay.run(ctx)
		takeOver(relay, again)
		return
	}
	link, already, closePage, err := servePage(relay, stop, !*quiet)
	if already {
		return // it runs already, and its window is open now
	}
	if err != nil {
		fatal(err)
	}
	keepStartup()
	done := make(chan struct{})
	go func() { relay.run(ctx); close(done) }()
	go relay.updates(ctx, windowShown)
	runWindow(ctx, relay, link, stop, *quiet, *updated) // until the user quits
	stop()
	<-done
	closePage()
	takeOver(relay, again)
}

// takeOver is the last thing: remove the program, or start the one that comes after it.
func takeOver(r *Relay, args []string) {
	r.mu.Lock()
	next, removed, file := r.after, r.removed, r.config.file
	r.mu.Unlock()
	if removed {
		forgetEverything(file)
		return
	}
	if next == nil {
		return
	}
	if !next.shown {
		args = append(args, "-background")
	}
	if next.updated {
		args = append(args, "-updated")
	}
	letOthersComeForward()
	if err := launch(next.program, args); err != nil {
		complain("IdleRelay could not start again. Open it yourself.")
		log.Print(err)
	}
}

// uninstall is what Settings, Apps of Windows calls, and -uninstall.
func uninstall(c *Config) {
	if !confirmUninstall() {
		return
	}
	// When it runs, it does this itself: it can tell the website on the way.
	if request, err := http.NewRequest("POST", "http://"+pageAddress+"/api/uninstall", strings.NewReader("{}")); err == nil {
		request.Header.Set("X-Secret", c.Page)
		if response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request); err == nil {
			response.Body.Close()
			if response.StatusCode == 200 {
				return
			}
		}
	}
	forgetEverything(c.file)
}

// forgetEverything removes the settings with the tokens, and then the program.
func forgetEverything(file string) {
	startWithComputer(false)
	os.Remove(file)
	os.Remove(file + ".new")
	os.Remove(filepath.Dir(file)) // only when it is empty
	removeInstalled()
}

func fatal(err error) {
	complain(err.Error())
	log.Fatal(err)
}
