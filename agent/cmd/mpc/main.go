// Command mpc is the Windows tray app: it keeps a tunnel to the relay open so that remote
// AIs holding the API key can use this PC's tools, and serves a localhost control page.
//
// Test hooks (environment):
//
//	MPC_NO_BROWSER=1       never open the browser (and never show a message box)
//	MPC_UI_URL_FILE=<path> write the local control page URL to <path> once it is up
//	MPC_RELAY_URL=<url>    relay to use (see config.ResolveRelayURL); without it and without a
//	                       relay_url in config.json the control page asks for the user's own relay
package main

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"mpc/internal/activity"
	"mpc/internal/apihandler"
	"mpc/internal/config"
	"mpc/internal/localui"
	"mpc/internal/registry"
	"mpc/internal/relayclient"
	"mpc/internal/tray"
	"mpc/internal/tunnel"
	"mpc/internal/window"
)

const (
	instanceName = `Local\Mpc`
	regMinDelay  = time.Second
	regMaxDelay  = 60 * time.Second

	noticeReregistered = "Kayıt yenilendi. AI uygulamanızdaki adresi ve anahtarı güncelleyin."
	noticeKeyNotSaved  = "Yeni anahtar kaydedilemedi: "
)

func main() {
	release, ok, err := acquireSingleInstance(instanceName)
	if err != nil {
		showError("Mpc başlatılamadı: " + err.Error())
		os.Exit(1)
	}
	if !ok {
		return // another instance is running: exit 0 silently
	}

	a, err := newApp()
	if err != nil {
		release()
		showError("Mpc başlatılamadı: " + err.Error())
		os.Exit(1)
	}
	tray.Run(a.menu()) // owns the main OS thread until Quit
	a.shutdown()
	release()
	os.Exit(a.exitCode)
}

type app struct {
	dir string
	log *activity.Log
	reg *registry.Registry

	ctx    context.Context // cancelled on quit; stops registration and the tunnel
	cancel context.CancelFunc

	changed      chan struct{} // tray refresh signal (buffered 1)
	accepted     chan struct{} // closed once the user accepted
	acceptOnce   sync.Once
	relaySet     chan struct{} // closed once a relay URL is known
	relayOnce    sync.Once
	relayMu      sync.Mutex // one relay check-and-save at a time
	rotateMu     sync.Mutex // one key rotation at a time
	shutdownOnce sync.Once

	mu         sync.Mutex // guards the fields below
	cfg        config.Config
	relayURL   string // "" until the user enters their relay (needsRelay)
	needsRelay bool   // no relay configured: the control page asks for one
	configLost bool   // config.json was unreadable and moved aside at startup
	notice     string // shown on the control page
	tun        *tunnel.Client
	tunDone    chan struct{}
	uiURL      string
	stopUI     func()
	exitCode   int
}

func newApp() (*app, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	log, err := activity.Open(filepath.Join(dir, "logs"))
	if err != nil {
		return nil, err
	}
	reg := registry.New(log)
	for _, s := range registry.Builtin() {
		reg.Add(s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &app{
		dir:      dir,
		log:      log,
		reg:      reg,
		ctx:      ctx,
		cancel:   cancel,
		changed:  make(chan struct{}, 1),
		accepted: make(chan struct{}),
		relaySet: make(chan struct{}),
	}, nil
}

func (a *app) menu() tray.Menu {
	return tray.Menu{
		Status: a.status,
		MCPURL: func() string { return a.uiState().MCPURL },
		APIKey: func() string { return a.uiState().APIKey },
		Paused: a.reg.Paused,
		SetPaused: func(p bool) {
			a.reg.SetPaused(p)
			a.notify()
		},
		OpenPanel: func() {
			a.mu.Lock()
			u := a.uiURL
			a.mu.Unlock()
			if u != "" {
				a.openPanel(u)
			}
		},
		RotateKey: a.rotateKey,
		Autostart: config.Autostart,
		SetAutostart: func(enabled bool) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			return config.SetAutostart(enabled, exe)
		},
		Changed: a.changed,
		OnReady: a.start,
		OnQuit:  a.shutdown,
	}
}

// notify asks the tray to refresh; never blocks.
func (a *app) notify() {
	select {
	case a.changed <- struct{}{}:
	default:
	}
}

// status: "setup" until a relay is configured; paused overrides the tunnel; before the tunnel
// exists the app is "connecting".
func (a *app) status() string {
	a.mu.Lock()
	t, setup := a.tun, a.needsRelay
	a.mu.Unlock()
	if setup {
		return "setup"
	}
	if a.reg.Paused() {
		return "paused"
	}
	if t == nil {
		return string(tunnel.StatusConnecting)
	}
	return string(t.Status())
}

func (a *app) uiState() localui.State {
	st := localui.State{Status: a.status(), Paused: a.reg.Paused()}
	a.mu.Lock()
	defer a.mu.Unlock()
	st.Accepted = a.cfg.Accepted
	st.Notice = a.notice
	st.NeedsRelay = a.needsRelay
	st.RelayURL = a.relayURL
	base := strings.TrimRight(a.relayURL, "/")
	if a.cfg.DeviceID != "" {
		st.HeaderBaseURL = base + "/d/" + a.cfg.DeviceID
	}
	if a.cfg.APIKey != "" {
		st.APIKey = a.cfg.APIKey
		st.MCPURL = base + "/k/" + a.cfg.APIKey + "/mcp"
		st.OpenAPIURL = base + "/k/" + a.cfg.APIKey + "/openapi.json"
	}
	return st
}

// start runs the startup flow on its own goroutine while the tray is already visible:
// load config → local UI → consent → relay URL (if none yet) → registration → tunnel.
func (a *app) start() {
	cfg, _, err := config.Load(a.dir)
	lost := false
	if err != nil {
		// Typically DPAPI can no longer decrypt (password reset, profile restore): rather than
		// failing on every launch, keep the old file for reference and start over.
		bad, merr := config.MoveAside(a.dir, time.Now())
		if merr != nil {
			a.fail("Ayarlar okunamadı: " + err.Error())
			return
		}
		showNotice("Ayarlar okunamadı; yeni bir kayıt oluşturulacak. Eski dosya: " + bad)
		cfg, lost = config.Config{}, true
	}
	relayURL := config.ResolveRelayURL(cfg)
	if relayURL != "" {
		if err := config.CheckRelayURL(relayURL); err != nil {
			a.fail(err.Error())
			return
		}
	}
	a.mu.Lock()
	a.cfg = cfg
	a.relayURL = relayURL
	a.needsRelay = relayURL == ""
	a.configLost = lost
	a.mu.Unlock()
	if cfg.Accepted {
		a.acceptOnce.Do(func() { close(a.accepted) })
	}
	if relayURL != "" {
		a.relayOnce.Do(func() { close(a.relaySet) })
	}

	uiURL, stopUI, err := localui.Start(a.log, localui.Actions{
		State:  a.uiState,
		Accept: a.accept,
		Pause: func() {
			a.reg.SetPaused(true)
			a.notify()
		},
		Resume: func() {
			a.reg.SetPaused(false)
			a.notify()
		},
		RotateKey: a.rotateKey,
		SetRelay:  a.setRelay,
	})
	if err != nil {
		a.fail("Kontrol paneli başlatılamadı: " + err.Error())
		return
	}
	stopUI = sync.OnceFunc(stopUI) // shutdown may race with the check below
	a.mu.Lock()
	a.uiURL, a.stopUI = uiURL, stopUI
	a.mu.Unlock()
	if a.ctx.Err() != nil { // quit while starting
		stopUI()
		return
	}
	if p := os.Getenv("MPC_UI_URL_FILE"); p != "" {
		_ = os.WriteFile(p, []byte(uiURL), 0o600)
	}

	if !cfg.Accepted || relayURL == "" {
		a.openPanel(uiURL)
	}
	for _, ch := range []chan struct{}{a.accepted, a.relaySet} {
		select {
		case <-ch:
		case <-a.ctx.Done():
			return
		}
	}

	if !a.ensureRegistered(false) {
		return // quitting
	}

	done := make(chan struct{})
	a.mu.Lock()
	a.tunDone = done
	a.mu.Unlock()
	go func() {
		defer close(done)
		a.runTunnel()
	}()
}

// runTunnel keeps the tunnel running until quit (or replacement). When the relay rejects the
// device credentials it registers the device again and reconnects with the new credentials.
func (a *app) runTunnel() {
	var wait time.Duration // before an automatic re-registration; grows if 401s repeat
	for {
		a.mu.Lock()
		relayURL, id, secret := a.relayURL, a.cfg.DeviceID, a.cfg.DeviceSecret
		a.mu.Unlock()
		base := strings.TrimRight(relayURL, "/")
		h := apihandler.New(a.reg, func() string { return base + "/d/" + id })
		tun := tunnel.NewClient(relayURL, id, secret, h)
		var connected atomic.Bool
		tun.OnStatus(func(s tunnel.Status) {
			if s == tunnel.StatusConnected {
				connected.Store(true)
			}
			a.notify()
		})
		a.mu.Lock()
		a.tun = tun
		a.mu.Unlock()
		a.notify()
		err := tun.Run(a.ctx) // ErrReplaced leaves the status at "replaced"
		a.notify()
		if !errors.Is(err, tunnel.ErrUnauthorized) || a.ctx.Err() != nil {
			return
		}
		// The relay no longer knows this device (relay changed or its state was wiped).
		if connected.Load() {
			wait = 0
		}
		if !a.sleep(wait) {
			return
		}
		wait = min(max(2*wait, regMinDelay), regMaxDelay)
		if !a.ensureRegistered(true) {
			return
		}
	}
}

// sleep waits d (or not at all if d <= 0); false means the app is quitting.
func (a *app) sleep(d time.Duration) bool {
	if d <= 0 {
		return a.ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-a.ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// needsReregister reports whether a registered device must register again because the
// relay in use is not the one it was registered on (or that is unknown).
func needsReregister(cfg config.Config, relay string) bool {
	return cfg.DeviceID != "" && strings.TrimRight(cfg.RegisteredRelay, "/") != strings.TrimRight(relay, "/")
}

// ensureRegistered registers the device if it has no registration on the current relay (or
// always when force is set), retrying with backoff until it succeeds. A registration that
// replaces an earlier one sets a notice asking the user to update their AI apps.
// It returns false only when the app is quitting.
func (a *app) ensureRegistered(force bool) bool {
	a.mu.Lock()
	cfg, relayURL, lost := a.cfg, a.relayURL, a.configLost
	a.mu.Unlock()
	if !force && cfg.DeviceID != "" && !needsReregister(cfg, relayURL) {
		return true
	}
	renewed := cfg.DeviceID != "" || lost
	delay := regMinDelay
	for {
		id, secret, key, err := relayclient.Register(a.ctx, relayURL)
		if err == nil {
			a.mu.Lock()
			c := a.cfg
			c.DeviceID, c.DeviceSecret, c.APIKey, c.RegisteredRelay = id, secret, key, relayURL
			err = config.Save(a.dir, c)
			if err == nil {
				a.cfg = c
				if renewed {
					a.notice = noticeReregistered
				}
			}
			a.mu.Unlock()
			if err != nil {
				a.fail("Ayarlar kaydedilemedi: " + err.Error())
				return false
			}
			a.notify()
			return true
		}
		t := time.NewTimer(delay)
		select {
		case <-a.ctx.Done():
			t.Stop()
			return false
		case <-t.C:
		}
		delay = min(delay*2, regMaxDelay)
	}
}

func (a *app) accept() error {
	a.mu.Lock()
	if !a.cfg.Accepted {
		c := a.cfg
		c.Accepted = true
		if err := config.Save(a.dir, c); err != nil {
			a.mu.Unlock()
			return fmt.Errorf("ayarlar kaydedilemedi: %w", err)
		}
		a.cfg = c
	}
	a.mu.Unlock()
	a.acceptOnce.Do(func() { close(a.accepted) })
	a.notify()
	return nil
}

// setRelay checks that raw is an https URL of an Mpc relay, saves it and lets the startup flow
// go on. Only used while no relay is configured. Its errors are Turkish: the page shows them.
func (a *app) setRelay(raw string) error {
	a.relayMu.Lock()
	defer a.relayMu.Unlock()
	a.mu.Lock()
	setup := a.needsRelay
	a.mu.Unlock()
	if !setup {
		return errors.New("Relay adresi zaten ayarlı.")
	}
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if err := config.CheckRelayURL(u); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	if err := relayclient.Probe(ctx, u); err != nil {
		if errors.Is(err, relayclient.ErrNotRelay) {
			return errors.New("Bu adreste bir Mpc relay bulunamadı. Adresi kontrol edin.")
		}
		return errors.New("Relay'e ulaşılamadı. Adresi ve internet bağlantınızı kontrol edin.")
	}
	a.mu.Lock()
	c := a.cfg
	c.RelayURL = u
	if err := config.Save(a.dir, c); err != nil {
		a.mu.Unlock()
		return fmt.Errorf("ayarlar kaydedilemedi: %w", err)
	}
	a.cfg, a.relayURL, a.needsRelay = c, u, false
	a.mu.Unlock()
	a.relayOnce.Do(func() { close(a.relaySet) })
	a.notify()
	return nil
}

func (a *app) rotateKey() error {
	a.rotateMu.Lock()
	defer a.rotateMu.Unlock()
	a.mu.Lock()
	relayURL, id, secret := a.relayURL, a.cfg.DeviceID, a.cfg.DeviceSecret
	a.mu.Unlock()
	if id == "" {
		return errors.New("cihaz henüz kaydedilmedi")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	key, err := relayclient.RotateKey(ctx, relayURL, id, secret)
	if err != nil {
		return fmt.Errorf("anahtar yenilenemedi: %w", err)
	}
	// The old key no longer works, so the new one is kept in memory even if saving fails.
	a.mu.Lock()
	if a.cfg.DeviceID != id { // re-registered meanwhile: this key belongs to the old device
		a.mu.Unlock()
		return errors.New("cihaz kaydı yenilendi; anahtarı tekrar yenileyin")
	}
	a.cfg.APIKey = key
	err = config.Save(a.dir, a.cfg)
	if err != nil {
		a.notice = noticeKeyNotSaved + err.Error()
	} else if strings.HasPrefix(a.notice, noticeKeyNotSaved) {
		a.notice = ""
	}
	a.mu.Unlock()
	a.notify()
	if err != nil {
		return fmt.Errorf("yeni anahtar kaydedilemedi: %w", err)
	}
	return nil
}

// shutdown stops the tunnel and the local UI. Idempotent.
func (a *app) shutdown() {
	a.shutdownOnce.Do(func() {
		a.cancel()
		window.Close()
		a.mu.Lock()
		stop, done := a.stopUI, a.tunDone
		a.mu.Unlock()
		if stop != nil {
			stop()
		}
		if done != nil {
			select { // give the tunnel a moment to close the socket cleanly
			case <-done:
			case <-time.After(3 * time.Second):
			}
		}
	})
}

// fail reports a fatal startup error and quits the app with exit code 1.
func (a *app) fail(msg string) {
	a.mu.Lock()
	a.exitCode = 1
	a.mu.Unlock()
	showError(msg)
	a.shutdown()
	tray.Quit()
}

func headless() bool { return os.Getenv("MPC_NO_BROWSER") == "1" }

// openPanel shows the control page in the app's own window, or in the default browser when
// the WebView2 runtime is missing or the window cannot be created.
func (a *app) openPanel(u string) {
	if headless() {
		return
	}
	err := window.Open(window.Options{
		URL:     u,
		DataDir: filepath.Join(a.dir, "webview"),
		Title:   "Mpc",
		Icon:    tray.ICO(windowIconColor),
	})
	if err != nil {
		openBrowser(u)
	}
}

// windowIconColor is the window/taskbar icon colour (the control page's accent blue).
var windowIconColor = color.RGBA{R: 0x1f, G: 0x5f, B: 0xbf, A: 0xff}

// openBrowser opens u in the default browser via ShellExecute (no console window).
func openBrowser(u string) {
	if headless() {
		return
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil || errors.Is(err, syscall.Errno(windows.S_FALSE)) {
			defer windows.CoUninitialize()
		}
		verb, _ := windows.UTF16PtrFromString("open")
		file, err := windows.UTF16PtrFromString(u)
		if err != nil {
			return
		}
		_ = windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
	}()
}

// showError shows a message box (the exe has no console); in headless test mode it writes to stderr.
func showError(msg string) {
	if headless() {
		fmt.Fprintln(os.Stderr, "mpc:", msg)
		return
	}
	messageBox(msg, windows.MB_ICONERROR)
}

// showNotice shows a non-fatal warning without blocking the caller; headless: stderr.
func showNotice(msg string) {
	if headless() {
		fmt.Fprintln(os.Stderr, "mpc:", msg)
		return
	}
	go messageBox(msg, windows.MB_ICONWARNING)
}

func messageBox(msg string, icon uint32) {
	text, _ := windows.UTF16PtrFromString(msg)
	caption, _ := windows.UTF16PtrFromString("Mpc")
	_, _ = windows.MessageBox(0, text, caption, windows.MB_OK|icon)
}
