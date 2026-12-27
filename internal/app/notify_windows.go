package app

import (
	"encoding/xml"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"xiaomi-cameras/web"
)

const (
	appID = "XiaomiCameras"
	// Scheme opens the app from a notification: xiaomi-cameras:clips/<did>/<time>.
	Scheme = "xiaomi-cameras"
	// PauseHour is a place that is none: it holds back alerts instead.
	PauseHour = "pause/60"
)

const toastScript = `$ErrorActionPreference = 'Stop'
$null = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
$null = [Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime]
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$x.LoadXml($env:XC_TOAST)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('` + appID + `').Show((New-Object Windows.UI.Notifications.ToastNotification $x))`

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func toastXML(title, body, to string) string {
	buttons := ""
	if f := strings.Split(to, "/"); f[0] == "clips" && len(f) == 3 { // a detection
		button := func(name, to string) string {
			return fmt.Sprintf(`<action activationType="protocol" content="%s" arguments="%s"/>`, esc(name), esc(Scheme+":"+to))
		}
		buttons = "<actions>" + button("Play clip", to) + button("Watch live", "live/"+f[1]) + button("Pause for 1 hour", PauseHour) + "</actions>"
	}
	return fmt.Sprintf(`<toast activationType="protocol" launch="%s"><visual><binding template="ToastGeneric"><text>%s</text><text>%s</text></binding></visual>%s</toast>`,
		esc(Scheme+":"+to), esc(title), esc(body), buttons)
}

// registerToasts gives notifications their name and icon, and lets a click on
// one open the app. Everything is stored for this Windows user only.
func (a *App) registerToasts() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	icon := a.cache.Path("icon.png")
	if b, err := web.Files.ReadFile("icon.png"); err == nil {
		_ = os.MkdirAll(filepath.Dir(icon), 0o700)
		_ = os.WriteFile(icon, b, 0o600)
	}
	set := func(path string, values map[string]string) error {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+path, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		for name, v := range values {
			if err = k.SetStringValue(name, v); err != nil {
				return err
			}
		}
		return nil
	}
	if err = set(`AppUserModelId\`+appID, map[string]string{"DisplayName": Name, "IconUri": icon}); err != nil {
		return err
	}
	if err = set(Scheme, map[string]string{"": "URL:" + Name, "URL Protocol": ""}); err != nil {
		return err
	}
	return set(Scheme+`\shell\open\command`, map[string]string{"": `"` + exe + `" "%1"`})
}

// notify shows a Windows notification, whether or not the window is open.
func (a *App) notify(title, body, to string) {
	go func() {
		if err := a.toast(title, body, to); err != nil {
			log.Printf("notification: %v", err)
		}
	}()
}

func (a *App) toast(title, body, to string) error {
	if err := a.registerToasts(); err != nil {
		return err
	}
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", toastScript)
	cmd.Env = append(os.Environ(), "XC_TOAST="+toastXML(title, body, to))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
