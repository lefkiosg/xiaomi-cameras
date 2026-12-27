package app

import (
	"errors"
	"log"
	"os"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// setAutostart starts the app without a window when this user signs in.
func setAutostart(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err = k.DeleteValue("XiaomiCameras"); errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue("XiaomiCameras", `"`+exe+`" --background`)
}

// KeepAutostart lets Windows start the edition that was opened last, from
// where it is now.
func (a *App) KeepAutostart() {
	if a.prefs().Autostart {
		if err := setAutostart(true); err != nil {
			log.Printf("start with Windows: %v", err)
		}
	}
}
