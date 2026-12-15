package window

import (
	"errors"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// ErrUnavailable means the WebView2 runtime is not installed; callers fall back to the browser.
var ErrUnavailable = errors.New("window: WebView2 runtime not installed")

// Options for Open.
type Options struct {
	URL     string // page to show
	DataDir string // WebView2 profile folder (must be writable without admin rights)
	Title   string
	Icon    []byte // ICO file for the title bar and taskbar; nil keeps the default icon
}

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procShowWindow       = user32.NewProc("ShowWindow")
	procSetForeground    = user32.NewProc("SetForegroundWindow")
	procSendMessage      = user32.NewProc("SendMessageW")
	procCreateIcon       = user32.NewProc("CreateIconFromResourceEx")
)

const (
	smCxScreen = 0
	smCyScreen = 1
	smCxIcon   = 11
	smCxSmIcon = 49
	swRestore  = 9
	wmSetIcon  = 0x0080
	iconSmall  = 0
	iconBig    = 1
)

var (
	mu  sync.Mutex // serialises Open/Close; guards cur
	cur webview2.WebView
)

// Open shows opts.URL in the app window, creating it if needed; an open window is brought to
// the front instead. Closing the window only closes the window (the app keeps running in the
// tray). It returns ErrUnavailable, or another error, when no window could be shown.
func Open(opts Options) error {
	mu.Lock()
	defer mu.Unlock()
	if w := cur; w != nil {
		w.Dispatch(func() {
			w.Navigate(opts.URL)
			front(uintptr(w.Window()))
		})
		return nil
	}
	// The library ends the whole process if WebView2 is missing, so check first.
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		return ErrUnavailable
	}
	created := make(chan webview2.WebView, 1)
	go run(opts, created)
	w := <-created
	if w == nil {
		return errors.New("window: could not create the WebView2 window")
	}
	cur = w
	return nil
}

// Close closes the window if it is open (on quit).
func Close() {
	mu.Lock()
	w := cur
	mu.Unlock()
	if w != nil {
		w.Dispatch(w.Destroy)
	}
}

// run owns the window: a Win32 window and its message loop live on one OS thread, separate
// from the tray's thread.
func run(opts Options, created chan<- webview2.WebView) {
	runtime.LockOSThread() // never unlocked: the thread ends with this goroutine
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	width, height := fitSize(int(sw), int(sh))
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  opts.DataDir,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  opts.Title,
			Width:  uint(width),
			Height: uint(height),
			Center: true,
		},
	})
	if w == nil {
		created <- nil
		return
	}
	hwnd := uintptr(w.Window())
	setIcon(hwnd, opts.Icon)
	w.Navigate(opts.URL)
	front(hwnd)
	created <- w
	w.Run() // returns when the window is closed (WM_DESTROY posts WM_QUIT)
	mu.Lock()
	if cur == w {
		cur = nil
	}
	mu.Unlock()
}

func front(hwnd uintptr) {
	_, _, _ = procShowWindow.Call(hwnd, swRestore)
	_, _, _ = procSetForeground.Call(hwnd)
}

// setIcon sets the title bar (small) and taskbar (big) icons, each from the best ICO entry.
func setIcon(hwnd uintptr, ico []byte) {
	for _, k := range []struct{ kind, metric uintptr }{{iconSmall, smCxSmIcon}, {iconBig, smCxIcon}} {
		px, _, _ := procGetSystemMetrics.Call(k.metric)
		img, err := iconImage(ico, int(px))
		if err != nil {
			return
		}
		// fIcon=TRUE, version 0x00030000, LR_DEFAULTCOLOR
		h, _, _ := procCreateIcon.Call(uintptr(unsafe.Pointer(&img[0])), uintptr(len(img)), 1, 0x00030000, px, px, 0)
		if h != 0 {
			_, _, _ = procSendMessage.Call(hwnd, wmSetIcon, k.kind, h)
		}
	}
}
