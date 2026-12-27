// AfkRelay lets your own IdleClient accounts join Minecraft servers from your home internet connection, and nothing else. See README.md.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
)

var version = "development"

const usual = "https://afk.xfirebox.net"

// Config is the only file this program writes: config.json in the folder for settings of your user, readable only by you.
type Config struct {
	Site   string `json:"site"`
	Token  string `json:"token"` // lets this computer act as this relay, nothing more
	Name   string `json:"name"`
	Paused bool   `json:"paused"`
	Page   string `json:"page"` // the secret in the address of the page on this computer
	file   string
}

func loadConfig(folder string) (*Config, error) {
	if folder == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		folder = filepath.Join(base, "afk-relay")
	}
	c := &Config{file: filepath.Join(folder, "config.json")}
	if data, err := os.ReadFile(c.file); err == nil {
		if err := json.Unmarshal(data, c); err != nil {
			return nil, fmt.Errorf("%s is damaged. Delete it and connect again", c.file)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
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
	code := flag.String("code", "", "the code from the website, to connect this computer")
	quiet := flag.Bool("background", false, "start in the tray, without opening the window")
	site := flag.String("site", "", "another website than "+usual)
	folder := flag.String("config", "", "another folder for the settings")
	pause := flag.Bool("pause", false, "start paused; without it a pause from before stays")
	resume := flag.Bool("resume", false, "end a pause from before")
	show := flag.Bool("version", false, "show the version")
	flag.Parse()
	if *show {
		fmt.Println(version)
		return
	}
	log.SetFlags(log.Ldate | log.Ltime)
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
	relay := newRelay(config)
	if *code != "" {
		if err := relay.pair(*code); err != nil {
			fatal(err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *headless {
		if config.Token == "" {
			log.Fatal("Add a connection on IdleClient, then start this once with -headless -code AAAAA-AAAAA")
		}
		if config.Paused {
			log.Print("Paused. Start it with -resume to go on.")
		}
		relay.run(ctx)
		relay.drop()
		return
	}
	link, already, err := servePage(relay, stop, !*quiet)
	if already {
		return // it runs already, and its window is open now
	}
	if err != nil {
		fatal(err)
	}
	keepStartup()
	done := make(chan struct{})
	go func() { relay.run(ctx); relay.drop(); close(done) }()
	runWindow(ctx, relay, link, stop, *quiet) // until the user quits
	stop()
	<-done
}

func fatal(err error) {
	complain(err.Error())
	log.Fatal(err)
}
