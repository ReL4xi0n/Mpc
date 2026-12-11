// Package tray shows the system tray icon and menu. It knows nothing about the tunnel,
// registry or config: main supplies the state and actions through Menu.
package tray

import (
	"fyne.io/systray"
)

// Menu wires the tray to the app. Every func must be safe to call from any goroutine.
type Menu struct {
	Status func() string // connecting|connected|offline|replaced|unauthorized|paused
	MCPURL func() string // "" until the device is registered
	APIKey func() string // "" until the device is registered
	Paused func() bool

	SetPaused    func(paused bool)
	OpenPanel    func()
	RotateKey    func() error
	Autostart    func() (bool, error)
	SetAutostart func(enabled bool) error

	// Changed is signalled whenever Status, Paused or the key may have changed.
	Changed <-chan struct{}
	// OnReady runs (on its own goroutine) once the tray icon is visible.
	OnReady func()
	// OnQuit runs when "Çıkış" is clicked, before the tray closes.
	OnQuit func()
}

// Quit closes the tray; Run then returns. Safe to call more than once.
func Quit() { systray.Quit() }

// Run shows the tray and blocks until Quit. It must be called from main (the main OS thread).
func Run(m Menu) {
	systray.Run(func() { onReady(m) }, nil)
}

func onReady(m Menu) {
	systray.SetTitle("Mpc")

	mStatus := systray.AddMenuItem("", "")
	mStatus.Disable()
	systray.AddSeparator()
	mCopyURL := systray.AddMenuItem("Adresi kopyala", "")
	mCopyKey := systray.AddMenuItem("Anahtarı kopyala", "")
	mPause := systray.AddMenuItem("Duraklat", "")
	mPanel := systray.AddMenuItem("Kontrol panelini aç", "")
	mRotate := systray.AddMenuItem("Anahtarı yenile", "")
	systray.AddSeparator()
	auto, _ := m.Autostart()
	mAuto := systray.AddMenuItemCheckbox("Windows ile başlat", "", auto)
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Çıkış", "")

	lastStatus := ""
	refresh := func() {
		st := m.Status()
		if st != lastStatus {
			lastStatus = st
			label := statusLabel(st)
			mStatus.SetTitle(label)
			systray.SetIcon(ICO(statusColor(st)))
			systray.SetTooltip("Mpc: " + label)
		}
		if m.Paused() {
			mPause.SetTitle("Devam et")
		} else {
			mPause.SetTitle("Duraklat")
		}
		for _, it := range []*systray.MenuItem{mCopyURL, mCopyKey, mRotate} {
			if m.APIKey() == "" {
				it.Disable()
			} else {
				it.Enable()
			}
		}
	}
	refresh()

	rotating := make(chan struct{}, 1) // at most one rotation at a time
	go func() {
		for {
			select {
			case <-m.Changed:
			case <-mCopyURL.ClickedCh:
				if u := m.MCPURL(); u != "" {
					_ = CopyText(u)
				}
			case <-mCopyKey.ClickedCh:
				if k := m.APIKey(); k != "" {
					_ = CopyText(k)
				}
			case <-mPause.ClickedCh:
				m.SetPaused(!m.Paused())
			case <-mPanel.ClickedCh:
				m.OpenPanel()
			case <-mRotate.ClickedCh:
				select {
				case rotating <- struct{}{}:
					go func() {
						defer func() { <-rotating }()
						_ = m.RotateKey() // on error the old key stays in use
					}()
				default:
				}
			case <-mAuto.ClickedCh:
				want := !mAuto.Checked()
				if m.SetAutostart(want) == nil {
					if want {
						mAuto.Check()
					} else {
						mAuto.Uncheck()
					}
				}
			case <-mQuit.ClickedCh:
				m.OnQuit()
				systray.Quit()
				return
			}
			refresh()
		}
	}()

	if m.OnReady != nil {
		go m.OnReady()
	}
}
