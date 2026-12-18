package main

import (
	_ "embed"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gogpu/systray"

	"lumistem/compiler-services/internal/executil"
	"lumistem/compiler-services/internal/logs"
)

//go:embed assets/tray-icon.png
var trayIconPNG []byte

//go:embed assets/tray-template.png
var trayTemplatePNG []byte

type trayController struct {
	tray         *systray.SystemTray
	statusItem   *systray.MenuItem
	webAppURL    string
	removeOnce   sync.Once
	lastOpenedAt atomic.Int64
}

func newTrayController(webAppURL string) *trayController {
	c := &trayController{
		tray:      systray.New(),
		webAppURL: webAppURL,
	}

	menu := systray.NewMenu()
	c.statusItem = menu.Add("Đang khởi động...", nil)
	c.statusItem.SetDisabled(true)
	menu.AddSeparator()
	menu.Add("Mở LumiSTEM Blockly", func() {
		go c.openWebApp()
	})
	menu.AddSeparator()
	menu.Add("Thoát", func() {
		go c.remove()
	})

	c.tray.SetAppName("LumiSTEM Compiler")
	c.tray.SetIcon(trayIconPNG)
	if runtime.GOOS == "darwin" {
		c.tray.SetTemplateIcon(trayTemplatePNG)
	}
	c.tray.SetTooltip("LumiSTEM Compiler")
	c.tray.SetMenu(menu)
	c.tray.OnClick(func() {
		go c.openWebApp()
	})

	return c
}

func (c *trayController) show() {
	c.tray.Show()
}

func (c *trayController) run() error {
	return c.tray.Run()
}

func (c *trayController) remove() {
	c.removeOnce.Do(func() {
		c.tray.Remove()
	})
}

func (c *trayController) setStatus(text string) {
	if c.statusItem != nil {
		c.statusItem.SetLabel(text)
	}
}

func (c *trayController) notify(title, message string) {
	if runtime.GOOS == "darwin" {
		// systray v0.3.0 calls AppKit directly from ShowNotification; use
		// osascript so notifications are safe from background goroutines.
		if err := startProcess("osascript",
			"-e", "on run argv",
			"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
			"-e", "end run",
			title, message,
		); err != nil {
			logs.Error("Notification: %v", err)
		}
		return
	}
	c.tray.ShowNotification(title, message)
}

func (c *trayController) openWebApp() {
	now := time.Now().UnixMilli()
	last := c.lastOpenedAt.Load()
	if now-last < 1500 || !c.lastOpenedAt.CompareAndSwap(last, now) {
		return
	}
	if err := openBrowser(c.webAppURL); err != nil {
		logs.Error("Open %s: %v", c.webAppURL, err)
		c.notify("LumiSTEM Compiler", "Không thể mở trình duyệt.")
	}
}

func openBrowser(rawURL string) error {
	switch runtime.GOOS {
	case "windows":
		return startProcess("rundll32", "url.dll,FileProtocolHandler", rawURL)
	case "darwin":
		return startProcess("open", rawURL)
	default:
		return startProcess("xdg-open", rawURL)
	}
}

func startProcess(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	executil.HideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
