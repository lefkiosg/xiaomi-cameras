// Command xiaomi-cameras shows Xiaomi cameras on a Windows computer.
package main

import (
	"cmp"
	"flag"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"xiaomi-cameras/internal/app"
	"xiaomi-cameras/internal/store"
)

// XIAOMI_CAMERAS_ADDRESS runs a second copy next to the normal one, for testing.
var address = cmp.Or(os.Getenv("XIAOMI_CAMERAS_ADDRESS"), "127.0.0.1:28450")

func main() {
	background := flag.Bool("background", false, "start without opening a window")
	flag.Parse()
	to, _ := strings.CutPrefix(flag.Arg(0), app.Scheme+":") // from a notification
	if err := run(*background, to); err != nil {
		text, _ := windows.UTF16PtrFromString(err.Error())
		title, _ := windows.UTF16PtrFromString(app.Name)
		_, _ = windows.MessageBox(0, text, title, windows.MB_ICONERROR)
		os.Exit(1)
	}
}

func run(background bool, to string) error {
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir, cacheDir := store.Dir(filepath.Join(config, "XiaomiCameras")), store.Dir(filepath.Join(cache, "XiaomiCameras"))
	a := app.New(dir, cacheDir, filepath.Join(home, "Videos", "Xiaomi Cameras"))
	key, err := a.AccessKey()
	if err != nil {
		return err
	}
	open := func(to string) {
		if err := openWindow("http://" + address + "/open?key=" + url.QueryEscape(key) + "&to=" + url.QueryEscape(to)); err != nil {
			log.Print(err)
		}
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		if background {
			return nil // the one that runs is good enough
		}
		if ln, err = takeOver(key, to); ln == nil {
			return err
		}
	}
	if err = os.MkdirAll(cacheDir.Path(), 0o700); err != nil {
		return err
	}
	if l, err := store.OpenLog(cacheDir, "app.log", 1<<20); err == nil {
		log.SetOutput(l)
	}
	log.Printf("started, %s version", app.Edition)
	srv := &http.Server{Handler: a.Handler(address, key, open), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	go a.Run()
	if !background {
		a.KeepAutostart()
		a.Go(to, open)
	}
	go a.Tray(open)
	// Without a window there is nothing to do, unless clips are archived.
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for idle := 0; ; {
		select {
		case <-tick.C:
			if a.Watched() || a.Busy() {
				idle = 0
			} else if idle++; idle >= 12 {
				a.Quit()
			}
		case <-a.Done():
			time.Sleep(300 * time.Millisecond) // let the window hear about it
			return srv.Close()
		}
	}
}

// openWindow shows the interface in its own browser window. Chrome comes first
// because it plays H.265 with the graphics card; Edge may need an extension.
func openWindow(address string) error {
	local := os.Getenv("LOCALAPPDATA")
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), local} {
		if p := filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"); exists(p) {
			return exec.Command(p, "--app="+address).Start()
		}
	}
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		if p := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"); exists(p) {
			return exec.Command(p, "--app="+address).Start()
		}
	}
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", address).Start()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
