//go:build windows

package main

import (
	"image"
	"log"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

const (
	taskbarWindowClass = "SwimUpstreamTaskbarStatus"
	taskbarSyncTimerID = 1
	taskbarSyncPeriod  = 400 // ms

	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmSettingChange  = 0x001A
	wmSetCursor      = 0x0020
	wmMouseActivate  = 0x0021
	wmDisplayChange  = 0x007E
	wmTimer          = 0x0113
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmRButtonUp      = 0x0205
	wmCaptureChanged = 0x0215
	wmDpiChanged     = 0x02E0
	wmApp            = 0x8000
	wmTaskbarSync    = wmApp + 1

	maNoActivate = 3

	wsPopup        = 0x80000000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExLayered    = 0x00080000
	wsExNoActivate = 0x08000000

	ttsAlwaysTip      = 0x01
	ttsNoPrefix       = 0x02
	ttfIDIsHwnd       = 0x0001
	ttfSubclass       = 0x0010
	ttmSetMaxTipWidth = 0x0400 + 24
	ttmAddToolW       = 0x0400 + 50
	ttmUpdateTipTextW = 0x0400 + 57

	iccBarClasses = 0x00000004

	hwndTopmost = ^uintptr(0)

	swHide        = 0
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoActivate = 0x0010
	swpShowWindow = 0x0040

	gwHwndPrev = 3

	monitorDefaultToNull    = 0
	monitorDefaultToNearest = 2
	mdtEffectiveDpi         = 0

	idcHand      = 32649
	ulwAlpha     = 0x00000002
	dibRgbColors = 0

	qunsNotPresent           = 1
	qunsRunningD3DFullScreen = 3
)

var (
	user32DLL   = windows.NewLazySystemDLL("user32.dll")
	gdi32DLL    = windows.NewLazySystemDLL("gdi32.dll")
	shell32DLL  = windows.NewLazySystemDLL("shell32.dll")
	shcoreDLL   = windows.NewLazySystemDLL("shcore.dll")
	kernel32DLL = windows.NewLazySystemDLL("kernel32.dll")
	comctl32DLL = windows.NewLazySystemDLL("comctl32.dll")

	procGetModuleHandleW             = kernel32DLL.NewProc("GetModuleHandleW")
	procInitCommonControlsEx         = comctl32DLL.NewProc("InitCommonControlsEx")
	procRegisterClassExW             = user32DLL.NewProc("RegisterClassExW")
	procCreateWindowExW              = user32DLL.NewProc("CreateWindowExW")
	procDestroyWindow                = user32DLL.NewProc("DestroyWindow")
	procDefWindowProcW               = user32DLL.NewProc("DefWindowProcW")
	procGetMessageW                  = user32DLL.NewProc("GetMessageW")
	procTranslateMessage             = user32DLL.NewProc("TranslateMessage")
	procDispatchMessageW             = user32DLL.NewProc("DispatchMessageW")
	procPostMessageW                 = user32DLL.NewProc("PostMessageW")
	procSendMessageW                 = user32DLL.NewProc("SendMessageW")
	procPostQuitMessage              = user32DLL.NewProc("PostQuitMessage")
	procRegisterWindowMessageW       = user32DLL.NewProc("RegisterWindowMessageW")
	procSetTimer                     = user32DLL.NewProc("SetTimer")
	procKillTimer                    = user32DLL.NewProc("KillTimer")
	procFindWindowW                  = user32DLL.NewProc("FindWindowW")
	procFindWindowExW                = user32DLL.NewProc("FindWindowExW")
	procGetWindowRect                = user32DLL.NewProc("GetWindowRect")
	procIsWindowVisible              = user32DLL.NewProc("IsWindowVisible")
	procIsIconic                     = user32DLL.NewProc("IsIconic")
	procGetForegroundWindow          = user32DLL.NewProc("GetForegroundWindow")
	procGetClassNameW                = user32DLL.NewProc("GetClassNameW")
	procGetWindow                    = user32DLL.NewProc("GetWindow")
	procMonitorFromWindow            = user32DLL.NewProc("MonitorFromWindow")
	procGetMonitorInfoW              = user32DLL.NewProc("GetMonitorInfoW")
	procGetDpiForWindow              = user32DLL.NewProc("GetDpiForWindow")
	procSetWindowPos                 = user32DLL.NewProc("SetWindowPos")
	procShowWindow                   = user32DLL.NewProc("ShowWindow")
	procUpdateLayeredWindow          = user32DLL.NewProc("UpdateLayeredWindow")
	procGetDC                        = user32DLL.NewProc("GetDC")
	procReleaseDC                    = user32DLL.NewProc("ReleaseDC")
	procLoadCursorW                  = user32DLL.NewProc("LoadCursorW")
	procSetCursor                    = user32DLL.NewProc("SetCursor")
	procSetCapture                   = user32DLL.NewProc("SetCapture")
	procReleaseCapture               = user32DLL.NewProc("ReleaseCapture")
	procCreateCompatibleDC           = gdi32DLL.NewProc("CreateCompatibleDC")
	procDeleteDC                     = gdi32DLL.NewProc("DeleteDC")
	procCreateDIBSection             = gdi32DLL.NewProc("CreateDIBSection")
	procSelectObject                 = gdi32DLL.NewProc("SelectObject")
	procDeleteObject                 = gdi32DLL.NewProc("DeleteObject")
	procSHQueryUserNotificationState = shell32DLL.NewProc("SHQueryUserNotificationState")
	procGetDpiForMonitor             = shcoreDLL.NewProc("GetDpiForMonitor")
)

var (
	taskbarClassOnce  sync.Once
	taskbarClassErr   error
	taskbarHandCursor uintptr
	taskbarCreatedMsg uint32

	taskbarWindowsMu sync.Mutex
	taskbarWindows   = map[uintptr]*taskbarStatusStrip{}
)

type winPoint struct{ X, Y int32 }
type winSize struct{ CX, CY int32 }
type winRect struct{ Left, Top, Right, Bottom int32 }

type winMsg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
	Private uint32
}

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type monitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type initCommonControlsEx struct {
	Size uint32
	ICC  uint32
}

type toolInfoW struct {
	Size       uint32
	Flags      uint32
	Hwnd       uintptr
	ID         uintptr
	Rect       winRect
	Hinst      uintptr
	Text       *uint16
	LParam     uintptr
	LpReserved unsafe.Pointer
}

type taskbarStatusStrip struct {
	onClick      func()
	onRightClick func()

	mu         sync.Mutex
	hwnd       uintptr
	closed     bool
	desired    statusBarRender
	desiredTip string

	// Owned exclusively by the dedicated Win32 UI thread below.
	tooltip     uintptr
	tipInfoSize uint32
	appliedTip  string
	timerActive bool
	shown       bool
	leftPressed bool
	placedRect  image.Rectangle
	rendered    statusBarRender
	renderedDPI int
	bitmap      []byte
	bitmapSize  image.Point
	bitmapDirty bool
}

func newTaskbarStatusStrip(onClick, onRightClick func()) *taskbarStatusStrip {
	s := &taskbarStatusStrip{onClick: onClick, onRightClick: onRightClick}
	ready := make(chan struct{})
	go s.run(ready)
	<-ready
	return s
}

func (s *taskbarStatusStrip) update(render statusBarRender, tip string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.desired = render
	s.desiredTip = tip
	hwnd := s.hwnd
	s.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmTaskbarSync, 0, 0)
	}
}

func (s *taskbarStatusStrip) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	hwnd := s.hwnd
	s.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func ensureTaskbarWindowClass() error {
	taskbarClassOnce.Do(func() {
		icc := initCommonControlsEx{Size: uint32(unsafe.Sizeof(initCommonControlsEx{})), ICC: iccBarClasses}
		_, _, _ = procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

		hInst, _, _ := procGetModuleHandleW.Call(0)
		taskbarHandCursor, _, _ = procLoadCursorW.Call(0, idcHand)
		className, err := windows.UTF16PtrFromString(taskbarWindowClass)
		if err != nil {
			taskbarClassErr = err
			return
		}
		wc := wndClassExW{
			Size:      uint32(unsafe.Sizeof(wndClassExW{})),
			WndProc:   syscall.NewCallback(taskbarWndProc),
			Instance:  hInst,
			Cursor:    taskbarHandCursor,
			ClassName: className,
		}
		atom, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		runtime.KeepAlive(className)
		if atom == 0 {
			taskbarClassErr = callErr
			return
		}
		if msgName, err := windows.UTF16PtrFromString("TaskbarCreated"); err == nil {
			msgID, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(msgName)))
			runtime.KeepAlive(msgName)
			taskbarCreatedMsg = uint32(msgID)
		}
	})
	return taskbarClassErr
}

func registerTaskbarStrip(hwnd uintptr, s *taskbarStatusStrip) {
	taskbarWindowsMu.Lock()
	taskbarWindows[hwnd] = s
	taskbarWindowsMu.Unlock()
}

func unregisterTaskbarStrip(hwnd uintptr) {
	taskbarWindowsMu.Lock()
	delete(taskbarWindows, hwnd)
	taskbarWindowsMu.Unlock()
}

func lookupTaskbarStrip(hwnd uintptr) *taskbarStatusStrip {
	taskbarWindowsMu.Lock()
	s := taskbarWindows[hwnd]
	taskbarWindowsMu.Unlock()
	return s
}

func (s *taskbarStatusStrip) run(ready chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	readyClosed := false
	signalReady := func() {
		if !readyClosed {
			readyClosed = true
			close(ready)
		}
	}
	defer signalReady()

	if err := ensureTaskbarWindowClass(); err != nil {
		log.Printf("无法注册任务栏状态窗口类 · %v", err)
		return
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, err := windows.UTF16PtrFromString(taskbarWindowClass)
	if err != nil {
		return
	}
	windowTitle, err := windows.UTF16PtrFromString(menuBarToolTip)
	if err != nil {
		return
	}
	hwnd, _, callErr := procCreateWindowExW.Call(
		wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowTitle)),
		wsPopup,
		0, 0, 1, 1,
		0, 0, hInst, 0,
	)
	runtime.KeepAlive(className)
	runtime.KeepAlive(windowTitle)
	if hwnd == 0 {
		log.Printf("无法创建任务栏状态窗口 · %v", callErr)
		return
	}

	registerTaskbarStrip(hwnd, s)
	s.mu.Lock()
	s.hwnd = hwnd
	closed := s.closed
	s.mu.Unlock()

	s.initTooltip(hInst)
	signalReady()

	if closed {
		procDestroyWindow.Call(hwnd)
	} else {
		s.sync()
	}

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (s *taskbarStatusStrip) initTooltip(hInst uintptr) {
	if s.hwnd == 0 {
		return
	}
	tipClass, err := windows.UTF16PtrFromString("tooltips_class32")
	if err != nil {
		return
	}
	tipHwnd, _, _ := procCreateWindowExW.Call(
		wsExTopmost|wsExToolWindow,
		uintptr(unsafe.Pointer(tipClass)),
		0,
		wsPopup|ttsNoPrefix|ttsAlwaysTip,
		0, 0, 0, 0,
		s.hwnd, 0, hInst, 0,
	)
	runtime.KeepAlive(tipClass)
	if tipHwnd == 0 {
		return
	}
	procSendMessageW.Call(tipHwnd, ttmSetMaxTipWidth, 0, 480)
	text, err := windows.UTF16FromString(menuBarToolTip)
	if err != nil {
		procDestroyWindow.Call(tipHwnd)
		return
	}
	ti := toolInfoW{
		Flags: ttfIDIsHwnd | ttfSubclass,
		Hwnd:  s.hwnd,
		ID:    s.hwnd,
		Text:  &text[0],
	}
	for _, size := range []uint32{
		uint32(unsafe.Sizeof(ti)),
		uint32(unsafe.Offsetof(ti.LpReserved)),
		uint32(unsafe.Offsetof(ti.LParam)),
	} {
		ti.Size = size
		ok, _, _ := procSendMessageW.Call(tipHwnd, ttmAddToolW, 0, uintptr(unsafe.Pointer(&ti)))
		runtime.KeepAlive(text)
		if ok != 0 {
			s.tooltip = tipHwnd
			s.tipInfoSize = size
			s.appliedTip = menuBarToolTip
			return
		}
	}
	procDestroyWindow.Call(tipHwnd)
}

func (s *taskbarStatusStrip) setTooltip(tip string) {
	if s.tooltip == 0 || tip == s.appliedTip {
		return
	}
	text, err := windows.UTF16FromString(tip)
	if err != nil {
		return
	}
	ti := toolInfoW{
		Size: s.tipInfoSize,
		Hwnd: s.hwnd,
		ID:   s.hwnd,
		Text: &text[0],
	}
	procSendMessageW.Call(s.tooltip, ttmUpdateTipTextW, 0, uintptr(unsafe.Pointer(&ti)))
	runtime.KeepAlive(text)
	s.appliedTip = tip
}

func (s *taskbarStatusStrip) setTimer(enabled bool) {
	if s.hwnd == 0 {
		return
	}
	if enabled && !s.timerActive {
		if id, _, _ := procSetTimer.Call(s.hwnd, taskbarSyncTimerID, taskbarSyncPeriod, 0); id != 0 {
			s.timerActive = true
		}
	} else if !enabled && s.timerActive {
		procKillTimer.Call(s.hwnd, taskbarSyncTimerID)
		s.timerActive = false
	}
}

func (s *taskbarStatusStrip) hide() {
	if s.hwnd != 0 && s.shown {
		procShowWindow.Call(s.hwnd, swHide)
		s.shown = false
	}
}

func (s *taskbarStatusStrip) sync() {
	s.mu.Lock()
	closed := s.closed
	render := s.desired
	tip := s.desiredTip
	s.mu.Unlock()
	if closed || s.hwnd == 0 {
		return
	}

	s.setTooltip(tip)
	if !render.badgesMode {
		s.setTimer(false)
		s.hide()
		return
	}
	s.setTimer(true)

	shellTray := findWindow("Shell_TrayWnd", 0)
	trayNotify := findWindow("TrayNotifyWnd", shellTray)
	if shellTray == 0 || trayNotify == 0 {
		s.hide()
		return
	}

	var barWinRect, trayWinRect winRect
	if ok, _, _ := procGetWindowRect.Call(shellTray, uintptr(unsafe.Pointer(&barWinRect))); ok == 0 {
		s.hide()
		return
	}
	if ok, _, _ := procGetWindowRect.Call(trayNotify, uintptr(unsafe.Pointer(&trayWinRect))); ok == 0 {
		s.hide()
		return
	}

	mon, _, _ := procMonitorFromWindow.Call(shellTray, monitorDefaultToNearest)
	monRect := monitorBounds(mon)
	if monRect.Empty() {
		monRect = rectFromWin(barWinRect)
	}
	dpi := taskbarDPI(shellTray, mon)

	if s.bitmap == nil || render != s.rendered || dpi != s.renderedDPI {
		img, err := renderStatusBarBadges(render.badges, render.dark, taskbarBadgeHeight(dpi))
		if err != nil {
			log.Printf("无法渲染任务栏行情 · %v", err)
			return
		}
		bgra := taskbarBadgeBGRA(img)
		if len(bgra) == 0 {
			s.hide()
			return
		}
		s.bitmap = bgra
		s.bitmapSize = img.Bounds().Size()
		s.rendered = render
		s.renderedDPI = dpi
		s.bitmapDirty = true
	}

	target, ok := computeTaskbarStatusBounds(taskbarLayoutInput{
		taskbar:    rectFromWin(barWinRect),
		tray:       rectFromWin(trayWinRect),
		monitor:    monRect,
		badgeSize:  s.bitmapSize,
		gap:        max(4, int(math.Round(8.0*float64(dpi)/96.0))),
		suppressed: s.isTaskbarSuppressed(shellTray, mon, monRect),
	})
	if !ok {
		s.hide()
		return
	}

	if s.bitmapDirty || !s.shown || target.Size() != s.placedRect.Size() {
		if !s.presentBitmap(target.Min, target.Size(), s.bitmap) {
			return
		}
		procSetWindowPos.Call(s.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpShowWindow)
		s.placedRect = target
		s.shown = true
		s.bitmapDirty = false
		return
	}

	if target != s.placedRect || isWindowAbove(shellTray, s.hwnd) {
		procSetWindowPos.Call(
			s.hwnd, hwndTopmost,
			uintptr(target.Min.X), uintptr(target.Min.Y),
			uintptr(target.Dx()), uintptr(target.Dy()),
			swpNoActivate|swpShowWindow,
		)
		s.placedRect = target
	}
}

func (s *taskbarStatusStrip) presentBitmap(pos, size image.Point, bgra []byte) bool {
	if s.hwnd == 0 || size.X <= 0 || size.Y <= 0 || len(bgra) != size.X*size.Y*4 {
		return false
	}
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return false
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return false
	}
	defer procDeleteDC.Call(memDC)

	hdr := bitmapInfoHeader{
		Size:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:    int32(size.X),
		Height:   -int32(size.Y),
		Planes:   1,
		BitCount: 32,
	}
	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(screenDC, uintptr(unsafe.Pointer(&hdr)), dibRgbColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hBmp == 0 || bits == nil {
		return false
	}
	defer procDeleteObject.Call(hBmp)

	copy(unsafe.Slice((*byte)(bits), len(bgra)), bgra)
	oldBmp, _, _ := procSelectObject.Call(memDC, hBmp)
	defer procSelectObject.Call(memDC, oldBmp)

	ptDst := winPoint{X: int32(pos.X), Y: int32(pos.Y)}
	sz := winSize{CX: int32(size.X), CY: int32(size.Y)}
	ptSrc := winPoint{}
	blend := uint32(255<<16 | 1<<24)
	ok, _, _ := procUpdateLayeredWindow.Call(
		s.hwnd, screenDC,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		memDC,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ulwAlpha,
	)
	return ok != 0
}

func (s *taskbarStatusStrip) isTaskbarSuppressed(shellTray, mon uintptr, monRect image.Rectangle) bool {
	if shellTray == 0 {
		return true
	}
	if vis, _, _ := procIsWindowVisible.Call(shellTray); vis == 0 {
		return true
	}
	if procSHQueryUserNotificationState.Find() == nil {
		var state uint32
		if hr, _, _ := procSHQueryUserNotificationState.Call(uintptr(unsafe.Pointer(&state))); hr == 0 {
			if state == qunsNotPresent || state == qunsRunningD3DFullScreen {
				return true
			}
		}
	}
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 || fg == shellTray || fg == s.hwnd {
		return false
	}
	if vis, _, _ := procIsWindowVisible.Call(fg); vis == 0 {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(fg); iconic != 0 {
		return false
	}
	switch windowClassName(fg) {
	case "Progman", "WorkerW", "Shell_SecondaryTrayWnd":
		return false
	}
	if mon != 0 {
		fgMon, _, _ := procMonitorFromWindow.Call(fg, monitorDefaultToNull)
		if fgMon != mon {
			return false
		}
	}
	var r winRect
	if ok, _, _ := procGetWindowRect.Call(fg, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return false
	}
	fgRect := rectFromWin(r)
	return fgRect.Min.X <= monRect.Min.X &&
		fgRect.Min.Y <= monRect.Min.Y &&
		fgRect.Max.X >= monRect.Max.X &&
		fgRect.Max.Y >= monRect.Max.Y
}

func (s *taskbarStatusStrip) dispatch(fn func()) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return
	}
	go mygo.RunOnMain(fn)
}

func taskbarWndProc(hwnd, rawMsg, wp, lp uintptr) uintptr {
	msg := uint32(rawMsg)
	s := lookupTaskbarStrip(hwnd)
	if s == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, rawMsg, wp, lp)
		return ret
	}

	switch msg {
	case wmMouseActivate:
		return maNoActivate
	case wmSetCursor:
		if taskbarHandCursor != 0 {
			procSetCursor.Call(taskbarHandCursor)
			return 1
		}
	case wmLButtonDown:
		s.leftPressed = true
		procSetCapture.Call(hwnd)
		return 0
	case wmLButtonUp:
		if s.leftPressed {
			s.leftPressed = false
			procReleaseCapture.Call()
			x := int(int16(uint16(lp & 0xFFFF)))
			y := int(int16(uint16((lp >> 16) & 0xFFFF)))
			sz := s.placedRect.Size()
			if x >= 0 && y >= 0 && x < sz.X && y < sz.Y {
				s.dispatch(s.onClick)
			}
		}
		return 0
	case wmCaptureChanged:
		s.leftPressed = false
		return 0
	case wmRButtonUp:
		s.dispatch(s.onRightClick)
		return 0
	case wmTaskbarSync, wmDisplayChange, wmSettingChange, wmDpiChanged:
		s.sync()
		return 0
	case wmTimer:
		if wp == taskbarSyncTimerID {
			s.sync()
			return 0
		}
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		s.setTimer(false)
		if s.tooltip != 0 {
			procDestroyWindow.Call(s.tooltip)
			s.tooltip = 0
		}
		unregisterTaskbarStrip(hwnd)
		s.mu.Lock()
		s.hwnd = 0
		s.mu.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	default:
		if taskbarCreatedMsg != 0 && msg == taskbarCreatedMsg {
			s.sync()
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, rawMsg, wp, lp)
	return ret
}

func findWindow(class string, parent uintptr) uintptr {
	cls, err := windows.UTF16PtrFromString(class)
	if err != nil {
		return 0
	}
	defer runtime.KeepAlive(cls)
	if parent == 0 {
		hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
		return hwnd
	}
	hwnd, _, _ := procFindWindowExW.Call(parent, 0, uintptr(unsafe.Pointer(cls)), 0)
	return hwnd
}

func monitorBounds(mon uintptr) image.Rectangle {
	if mon == 0 {
		return image.Rectangle{}
	}
	mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return image.Rectangle{}
	}
	return rectFromWin(mi.Monitor)
}

func taskbarDPI(shellTray, mon uintptr) int {
	if mon != 0 && procGetDpiForMonitor.Find() == nil {
		var dx, dy uint32
		if hr, _, _ := procGetDpiForMonitor.Call(mon, mdtEffectiveDpi, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx > 0 {
			return int(dx)
		}
	}
	if shellTray != 0 && procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(shellTray); dpi > 0 {
			return int(dpi)
		}
	}
	return 96
}

func isWindowAbove(target, ref uintptr) bool {
	if target == 0 || ref == 0 || target == ref {
		return false
	}
	cur := ref
	for range 256 {
		prev, _, _ := procGetWindow.Call(cur, gwHwndPrev)
		if prev == 0 || prev == ref {
			return false
		}
		if prev == target {
			return true
		}
		cur = prev
	}
	return false
}

func windowClassName(hwnd uintptr) string {
	var buf [64]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func rectFromWin(r winRect) image.Rectangle {
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}
