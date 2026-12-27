package app

import (
	"encoding/binary"
	"errors"
	"log"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"xiaomi-cameras/web"
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	registerClass   = user32.NewProc("RegisterClassExW")
	createWindow    = user32.NewProc("CreateWindowExW")
	defWindowProc   = user32.NewProc("DefWindowProcW")
	getMessage      = user32.NewProc("GetMessageW")
	dispatchMessage = user32.NewProc("DispatchMessageW")
	postMessage     = user32.NewProc("PostMessageW")
	postQuitMessage = user32.NewProc("PostQuitMessage")
	registerMessage = user32.NewProc("RegisterWindowMessageW")
	createPopupMenu = user32.NewProc("CreatePopupMenu")
	appendMenu      = user32.NewProc("AppendMenuW")
	setMenuDefault  = user32.NewProc("SetMenuDefaultItem")
	destroyMenu     = user32.NewProc("DestroyMenu")
	trackPopupMenu  = user32.NewProc("TrackPopupMenu")
	setForeground   = user32.NewProc("SetForegroundWindow")
	getCursorPos    = user32.NewProc("GetCursorPos")
	createIcon      = user32.NewProc("CreateIconFromResourceEx")
	shellNotifyIcon = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	utf16           = func(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }
	trayMessage     = uintptr(0x8001) // WM_APP + 1
	trayClass       = "XiaomiCamerasTray"
)

type notifyIconData struct { // NOTIFYICONDATAW
	size        uint32
	hwnd        uintptr
	id, flags   uint32
	message     uint32
	icon        uintptr
	tip         [128]uint16
	state, mask uint32
	info        [256]uint16
	version     uint32
	title       [64]uint16
	infoFlags   uint32
	guid        windows.GUID
	balloon     uintptr
}

type trayItem struct {
	name string // empty: a line
	run  func()
}

func (a *App) trayMenu(open func(to string)) []trayItem {
	p := a.prefs()
	pause := trayItem{"Pause alerts for 1 hour", func() { a.pause(time.Hour) }}
	if p.Snooze > time.Now().Unix() {
		pause = trayItem{"Resume alerts (paused until " + time.Unix(p.Snooze, 0).Format("15:04") + ")", func() { a.pause(0) }}
	}
	items := []trayItem{{"Open " + Name, func() { open("") }}}
	if p.Notify || a.rules.active() {
		items = append(items, pause)
	}
	items = append(items, trayItem{})
	for _, c := range a.cameras() {
		if c.rec.active() {
			items = append(items, trayItem{"Stop recording " + c.name(), func() {
				if _, err := c.stopRecording(); err != nil {
					log.Print(err)
				}
				a.publish("state", nil)
			}})
		}
	}
	return append(items, trayItem{"Quit", a.Quit})
}

// pause holds back detection alerts for a while, or resumes them with 0.
func (a *App) pause(d time.Duration) {
	p := a.prefs()
	if p.Snooze = 0; d > 0 {
		p.Snooze = time.Now().Add(d).Unix()
	}
	if err := a.setPrefs(p); err != nil {
		log.Printf("pausing alerts: %v", err)
	}
}

// Tray shows the app next to the clock until it ends, so that it can be seen
// and reached while no window is open.
func (a *App) Tray(open func(to string)) {
	runtime.LockOSThread() // a window belongs to its thread
	defer runtime.UnlockOSThread()
	if err := a.tray(open); err != nil {
		log.Printf("icon next to the clock: %v", err)
	}
}

func (a *App) tray(open func(to string)) error {
	icon, err := trayIcon()
	if err != nil {
		return err
	}
	data := notifyIconData{id: 1, flags: 1 | 2 | 4, message: uint32(trayMessage), icon: icon} // message, icon, tip
	data.size = uint32(unsafe.Sizeof(data))
	name, _ := windows.UTF16FromString(Name)
	copy(data.tip[:], name)
	add := func() bool {
		ok, _, _ := shellNotifyIcon.Call(0, uintptr(unsafe.Pointer(&data)))
		return ok != 0
	}
	restarted, _, _ := registerMessage.Call(uintptr(unsafe.Pointer(utf16("TaskbarCreated"))))

	proc := func(hwnd, msg, wparam, lparam uintptr) uintptr {
		switch msg {
		case trayMessage:
			switch lparam {
			case 0x202: // left button up
				go open("")
			case 0x205: // right button up
				a.popup(hwnd, a.trayMenu(open))
			}
			return 0
		case restarted: // Explorer crashed and forgot the icon
			add()
			return 0
		case 0x10: // WM_CLOSE
			postQuitMessage.Call(0)
			return 0
		}
		r, _, _ := defWindowProc.Call(hwnd, msg, wparam, lparam)
		return r
	}
	class := struct { // WNDCLASSEXW
		size, style                        uint32
		proc                               uintptr
		clsExtra, wndExtra                 int32
		instance, icon, cursor, background uintptr
		menu, name                         *uint16
		smallIcon                          uintptr
	}{proc: windows.NewCallback(proc), name: utf16(trayClass)}
	class.size = uint32(unsafe.Sizeof(class))
	if r, _, e := registerClass.Call(uintptr(unsafe.Pointer(&class))); r == 0 {
		return e
	}
	// An ordinary hidden window: message-only ones do not hear of Explorer.
	hwnd, _, e := createWindow.Call(0, uintptr(unsafe.Pointer(utf16(trayClass))), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if hwnd == 0 {
		return e
	}
	data.hwnd = hwnd
	for i := 0; !add(); i++ { // right after signing in, the taskbar may not be there yet
		if i == 30 {
			return errors.New("Windows did not accept it")
		}
		if !a.sleep(2 * time.Second) {
			return nil
		}
	}
	go func() {
		<-a.quit
		shellNotifyIcon.Call(2, uintptr(unsafe.Pointer(&data)))
		postMessage.Call(hwnd, 0x10, 0, 0)
	}()
	var msg struct {
		hwnd           uintptr
		message        uint32
		wparam, lparam uintptr
		time           uint32
		x, y           int32
		private        uint32
	}
	for {
		if r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
			return nil
		}
		dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (a *App) popup(hwnd uintptr, items []trayItem) {
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	for i, x := range items {
		if x.name == "" {
			appendMenu.Call(menu, 0x800, 0, 0)
			continue
		}
		appendMenu.Call(menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(utf16(x.name))))
	}
	setMenuDefault.Call(menu, 0, 1)
	var at struct{ x, y int32 }
	getCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	setForeground.Call(hwnd)                                                                          // or the menu would not close on a click elsewhere
	pick, _, _ := trackPopupMenu.Call(menu, 0x100|0x80|0x2, uintptr(at.x), uintptr(at.y), 0, hwnd, 0) // return the choice
	postMessage.Call(hwnd, 0, 0, 0)
	if pick > 0 && int(pick) <= len(items) {
		go items[pick-1].run()
	}
}

func trayIcon() (uintptr, error) {
	b, err := web.Files.ReadFile("icon.png")
	if err != nil {
		return 0, err
	}
	if len(b) < 24 || binary.BigEndian.Uint32(b[12:]) != 0x49484452 { // IHDR
		return 0, errors.New("the picture is not a PNG")
	}
	h, _, e := createIcon.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 1, 0x30000, 32, 32, 0)
	if h == 0 {
		return 0, e
	}
	return h, nil
}
