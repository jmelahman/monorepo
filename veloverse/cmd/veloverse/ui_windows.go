//go:build windows

package main

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")

	procGetModuleHandleW          = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW          = user32.NewProc("RegisterClassExW")
	procCreateWindowExW           = user32.NewProc("CreateWindowExW")
	procShowWindow                = user32.NewProc("ShowWindow")
	procUpdateWindow              = user32.NewProc("UpdateWindow")
	procDestroyWindow             = user32.NewProc("DestroyWindow")
	procGetMessageW               = user32.NewProc("GetMessageW")
	procTranslateMessage          = user32.NewProc("TranslateMessage")
	procDispatchMessageW          = user32.NewProc("DispatchMessageW")
	procPostMessageW              = user32.NewProc("PostMessageW")
	procPostQuitMessage           = user32.NewProc("PostQuitMessage")
	procDefWindowProcW            = user32.NewProc("DefWindowProcW")
	procBeginPaint                = user32.NewProc("BeginPaint")
	procEndPaint                  = user32.NewProc("EndPaint")
	procInvalidateRect            = user32.NewProc("InvalidateRect")
	procGetClientRect             = user32.NewProc("GetClientRect")
	procGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	procLoadCursorW               = user32.NewProc("LoadCursorW")
	procSetWindowTextW            = user32.NewProc("SetWindowTextW")
	procDrawTextW                 = user32.NewProc("DrawTextW")
	procFillRect                  = user32.NewProc("FillRect")
	procSetTimer                  = user32.NewProc("SetTimer")
	procKillTimer                 = user32.NewProc("KillTimer")
	procMessageBoxW               = user32.NewProc("MessageBoxW")
	procSetProcessDpiAware        = user32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForWindow           = user32.NewProc("GetDpiForWindow")
	procAdjustWindowRectEx        = user32.NewProc("AdjustWindowRectEx")
	procSetWindowPos              = user32.NewProc("SetWindowPos")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	procCreatePen              = gdi32.NewProc("CreatePen")
	procRoundRect              = gdi32.NewProc("RoundRect")
	procSetBkMode              = gdi32.NewProc("SetBkMode")
	procSetTextColor           = gdi32.NewProc("SetTextColor")
	procCreateFontW            = gdi32.NewProc("CreateFontW")

	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	wsOverlapped = 0x00000000
	wsCaption    = 0x00C00000
	wsSysMenu    = 0x00080000
	wsMinBox     = 0x00020000
	wsVisible    = 0x10000000
	wsExAppWin   = 0x00040000

	swShowNormal = 1

	wmDestroy     = 0x0002
	wmPaint       = 0x000F
	wmClose       = 0x0010
	wmEraseBkgnd  = 0x0014
	wmTimer       = 0x0113
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmMouseMove   = 0x0200
	wmApp         = 0x8000
	wmAppUpdate   = wmApp + 1
	wmAppClose    = wmApp + 2

	smCXScreen = 0
	smCYScreen = 1

	idcArrow = 32512

	transparent = 1
	srcCopy     = 0x00CC0020
	psSolid     = 0
	psNull      = 5

	dtLeft        = 0x00000000
	dtCenter      = 0x00000001
	dtRight       = 0x00000002
	dtVCenter     = 0x00000004
	dtSingleLine  = 0x00000020
	dtNoPrefix    = 0x00000800
	dtEndEllipsis = 0x00008000

	fwNormal   = 400
	fwSemiBold = 600
	fwBold     = 700

	mbOK        = 0x00000000
	mbIconError = 0x00000010

	dwmwaUseImmersiveDarkMode       = 20
	dwmwaUseImmersiveDarkModeLegacy = 19

	timerPulseID = 1
)

// BGR COLORREF helpers (Win32 COLORREF is 0x00BBGGRR).
func rgb(r, g, b uint8) uint32 {
	return uint32(r) | (uint32(g) << 8) | (uint32(b) << 16)
}

var (
	colBg           = rgb(0x12, 0x13, 0x18) // deep charcoal
	colTrack        = rgb(0x23, 0x26, 0x32) // progress bar track
	colAccent       = rgb(0xF5, 0x9E, 0x0B) // Veloverse amber
	colAccentBright = rgb(0xFB, 0xBF, 0x24)
	colTextPrimary  = rgb(0xF3, 0xF4, 0xF6)
	colTextMuted    = rgb(0x9C, 0xA3, 0xAF)
	colBtnBg        = rgb(0x1E, 0x21, 0x2B)
	colBtnHover     = rgb(0x2A, 0x2E, 0x3C)
	colBtnBorder    = rgb(0x36, 0x3B, 0x4B)
)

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

type rect struct {
	Left, Top, Right, Bottom int32
}

type point struct {
	X, Y int32
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type paintStruct struct {
	HDC         uintptr
	Erase       int32
	Paint       rect
	Restore     int32
	IncUpdate   int32
	RGBReserved [32]byte
}

type winProgressUI struct {
	mu          sync.Mutex
	hwnd        uintptr
	dpi         int32
	title       string
	subtitle    string
	headline    string
	detail      string
	progress    float64 // <0 = indeterminate
	pulsePhase  float64
	cancelRect  rect
	cancelHover bool
	cancelDown  bool

	canceled atomic.Bool
	closed   atomic.Bool
	ready    chan struct{}
	done     chan struct{}
}

var (
	activeWinUIMu sync.Mutex
	activeWinUI   *winProgressUI
	winClassOnce  sync.Once
	winClassName  = syscall.StringToUTF16Ptr("VeloverseProgressWindow")
)

func enableDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (HANDLE)-4
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		const ctxPerMonitorV2 = ^uintptr(3)
		_, _, _ = procSetProcessDpiAwarenessCtx.Call(ctxPerMonitorV2)
		return
	}
	if procSetProcessDpiAware.Find() == nil {
		_, _, _ = procSetProcessDpiAware.Call()
	}
}

func startProgressUI(mode string) progressUI {
	enableDPIAwareness()

	subtitle := "Installing"
	if mode == "upgrade" {
		subtitle = "Updating"
	}
	ui := &winProgressUI{
		dpi:      96,
		title:    "Veloverse",
		subtitle: subtitle,
		headline: "Preparing Veloverse...",
		detail:   "Connecting to release server",
		progress: -1,
		ready:    make(chan struct{}),
		done:     make(chan struct{}),
	}

	activeWinUIMu.Lock()
	activeWinUI = ui
	activeWinUIMu.Unlock()

	go ui.runLoop()
	<-ui.ready
	if ui.hwnd == 0 {
		return noopUI{}
	}
	return ui
}

func (u *winProgressUI) scale(px int32) int32 {
	dpi := u.dpi
	if dpi <= 0 {
		dpi = 96
	}
	return (px*dpi + 48) / 96
}

func (u *winProgressUI) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(u.done)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)

	winClassOnce.Do(func() {
		wc := wndClassExW{
			Size:      uint32(unsafe.Sizeof(wndClassExW{})),
			WndProc:   syscall.NewCallback(veloverseWndProc),
			Instance:  hInst,
			Cursor:    cursor,
			ClassName: winClassName,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	style := uintptr(wsOverlapped | wsCaption | wsSysMenu | wsMinBox)
	exStyle := uintptr(wsExAppWin)

	// Start with 96-DPI size, then refine once we have the window's monitor DPI.
	baseW, baseH := int32(520), int32(236)
	rc := rect{Right: baseW, Bottom: baseH}
	_, _, _ = procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), style, 0, exStyle)
	winW := rc.Right - rc.Left
	winH := rc.Bottom - rc.Top

	scrW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	scrH, _, _ := procGetSystemMetrics.Call(smCYScreen)
	posX := (int32(scrW) - winW) / 2
	posY := (int32(scrH) - winH) / 2

	titlePtr, _ := syscall.UTF16PtrFromString(u.title)
	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(winClassName)),
		uintptr(unsafe.Pointer(titlePtr)),
		style,
		uintptr(posX), uintptr(posY), uintptr(winW), uintptr(winH),
		0, 0, hInst, 0,
	)
	u.hwnd = hwnd
	if hwnd != 0 {
		if procGetDpiForWindow.Find() == nil {
			if d, _, _ := procGetDpiForWindow.Call(hwnd); d > 96 {
				u.dpi = int32(d)
				rcHi := rect{Right: u.scale(baseW), Bottom: u.scale(baseH)}
				_, _, _ = procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rcHi)), style, 0, exStyle)
				hiW := rcHi.Right - rcHi.Left
				hiH := rcHi.Bottom - rcHi.Top
				hiX := (int32(scrW) - hiW) / 2
				hiY := (int32(scrH) - hiH) / 2
				const swpNoZOrder = 0x0004
				_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(hiX), uintptr(hiY), uintptr(hiW), uintptr(hiH), swpNoZOrder)
			}
		}
		// Enable Windows 10/11 dark title bar.
		dark := int32(1)
		if procDwmSetWindowAttribute.Find() == nil {
			r, _, _ := procDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
			if r != 0 {
				_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkModeLegacy, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
			}
		}
		_, _, _ = procSetTimer.Call(hwnd, timerPulseID, 33, 0)
		_, _, _ = procShowWindow.Call(hwnd, swShowNormal)
		_, _, _ = procUpdateWindow.Call(hwnd)
	}
	close(u.ready)

	if hwnd == 0 {
		return
	}

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func veloverseWndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	activeWinUIMu.Lock()
	u := activeWinUI
	activeWinUIMu.Unlock()
	if u == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
		return r
	}

	switch message {
	case wmEraseBkgnd:
		return 1

	case wmTimer:
		u.mu.Lock()
		indet := u.progress < 0
		if indet {
			u.pulsePhase = math.Mod(u.pulsePhase+0.025, 1.0)
		}
		u.mu.Unlock()
		if indet {
			_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case wmAppUpdate:
		_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		return 0

	case wmAppClose:
		_, _, _ = procKillTimer.Call(hwnd, timerPulseID)
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmMouseMove:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		u.mu.Lock()
		inBtn := x >= u.cancelRect.Left && x <= u.cancelRect.Right && y >= u.cancelRect.Top && y <= u.cancelRect.Bottom
		changed := inBtn != u.cancelHover
		u.cancelHover = inBtn
		u.mu.Unlock()
		if changed {
			_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case wmLButtonDown:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		u.mu.Lock()
		u.cancelDown = x >= u.cancelRect.Left && x <= u.cancelRect.Right && y >= u.cancelRect.Top && y <= u.cancelRect.Bottom
		u.mu.Unlock()
		return 0

	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		u.mu.Lock()
		hit := u.cancelDown && x >= u.cancelRect.Left && x <= u.cancelRect.Right && y >= u.cancelRect.Top && y <= u.cancelRect.Bottom
		u.cancelDown = false
		u.mu.Unlock()
		if hit {
			u.canceled.Store(true)
			u.SetStatus("Canceling...", "Cleaning up temporary files")
		}
		return 0

	case wmClose:
		u.canceled.Store(true)
		u.SetStatus("Canceling...", "Cleaning up temporary files")
		return 0

	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0

	case wmPaint:
		u.paint(hwnd)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

func (u *winProgressUI) makeFont(pt int32, weight int32) uintptr {
	height := -((pt * u.dpi) / 72)
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	h, _, _ := procCreateFontW.Call(
		uintptr(height), 0, 0, 0, uintptr(weight),
		0, 0, 0, 1, 0, 0, 5, 0, // CLEARTYPE_QUALITY = 5
		uintptr(unsafe.Pointer(face)),
	)
	return h
}

func (u *winProgressUI) paint(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var cr rect
	_, _, _ = procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	w := cr.Right - cr.Left
	h := cr.Bottom - cr.Top
	if w <= 0 || h <= 0 {
		return
	}

	// Double-buffer to avoid flicker.
	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)
	defer func() {
		_, _, _ = procSelectObject.Call(memDC, oldBmp)
		_, _, _ = procDeleteObject.Call(bmp)
		_, _, _ = procDeleteDC.Call(memDC)
	}()

	u.mu.Lock()
	subtitle := u.subtitle
	headline := u.headline
	detail := u.detail
	prog := u.progress
	pulse := u.pulsePhase
	hover := u.cancelHover
	canceled := u.canceled.Load()
	u.mu.Unlock()

	// Background
	bgBrush, _, _ := procCreateSolidBrush.Call(uintptr(colBg))
	_, _, _ = procFillRect.Call(memDC, uintptr(unsafe.Pointer(&cr)), bgBrush)
	_, _, _ = procDeleteObject.Call(bgBrush)

	// Top 3px Veloverse amber accent stripe
	accentBrush, _, _ := procCreateSolidBrush.Call(uintptr(colAccent))
	topBar := rect{Left: 0, Top: 0, Right: w, Bottom: u.scale(3)}
	_, _, _ = procFillRect.Call(memDC, uintptr(unsafe.Pointer(&topBar)), accentBrush)
	_, _, _ = procDeleteObject.Call(accentBrush)

	_, _, _ = procSetBkMode.Call(memDC, transparent)
	padX := u.scale(28)

	// Brand header: "VELOVERSE" + right-aligned subtitle ("Installing" / "Updating")
	fBrand := u.makeFont(16, fwBold)
	oldFont, _, _ := procSelectObject.Call(memDC, fBrand)
	_, _, _ = procSetTextColor.Call(memDC, uintptr(colTextPrimary))
	brandRc := rect{Left: padX, Top: u.scale(22), Right: w - padX, Bottom: u.scale(52)}
	drawText(memDC, "VELOVERSE", &brandRc, dtLeft|dtVCenter|dtSingleLine|dtNoPrefix)
	_, _, _ = procSelectObject.Call(memDC, oldFont)
	_, _, _ = procDeleteObject.Call(fBrand)

	fSub := u.makeFont(10, fwSemiBold)
	_, _, _ = procSelectObject.Call(memDC, fSub)
	_, _, _ = procSetTextColor.Call(memDC, uintptr(colAccentBright))
	subRc := rect{Left: padX, Top: u.scale(22), Right: w - padX, Bottom: u.scale(52)}
	drawText(memDC, subtitle, &subRc, dtRight|dtVCenter|dtSingleLine|dtNoPrefix)
	_, _, _ = procDeleteObject.Call(fSub)

	// Headline
	fHead := u.makeFont(11, fwSemiBold)
	_, _, _ = procSelectObject.Call(memDC, fHead)
	_, _, _ = procSetTextColor.Call(memDC, uintptr(colTextPrimary))
	headRc := rect{Left: padX, Top: u.scale(68), Right: w - padX, Bottom: u.scale(92)}
	drawText(memDC, headline, &headRc, dtLeft|dtVCenter|dtSingleLine|dtNoPrefix|dtEndEllipsis)
	_, _, _ = procDeleteObject.Call(fHead)

	// Progress bar track
	barTop := u.scale(104)
	barH := u.scale(10)
	barW := w - 2*padX
	radius := barH
	fillRoundRect(memDC, padX, barTop, padX+barW, barTop+barH, radius, colTrack, colTrack)

	// Progress bar fill
	if prog >= 0 {
		clamped := math.Max(0, math.Min(1, prog))
		fillW := int32(math.Round(float64(barW) * clamped))
		if fillW > 0 {
			if fillW < barH {
				fillW = barH
			}
			fillRoundRect(memDC, padX, barTop, padX+fillW, barTop+barH, radius, colAccent, colAccent)
		}
	} else {
		segW := barW / 3
		travel := barW - segW
		// Smooth sine ease back-and-forth
		t := 0.5 - 0.5*math.Cos(pulse*2*math.Pi)
		segX := padX + int32(math.Round(float64(travel)*t))
		fillRoundRect(memDC, segX, barTop, segX+segW, barTop+barH, radius, colAccent, colAccent)
	}

	// Detail row (left: bytes/speed, right: percentage)
	fDet := u.makeFont(9, fwNormal)
	_, _, _ = procSelectObject.Call(memDC, fDet)
	_, _, _ = procSetTextColor.Call(memDC, uintptr(colTextMuted))
	detRc := rect{Left: padX, Top: u.scale(124), Right: w - padX - u.scale(54), Bottom: u.scale(146)}
	drawText(memDC, detail, &detRc, dtLeft|dtVCenter|dtSingleLine|dtNoPrefix|dtEndEllipsis)
	if prog >= 0 {
		pctRc := rect{Left: w - padX - u.scale(54), Top: u.scale(124), Right: w - padX, Bottom: u.scale(146)}
		pctText := fmt.Sprintf("%d%%", int(math.Round(math.Max(0, math.Min(1, prog))*100)))
		drawText(memDC, pctText, &pctRc, dtRight|dtVCenter|dtSingleLine|dtNoPrefix)
	}
	_, _, _ = procDeleteObject.Call(fDet)

	// Bottom-right Cancel button
	btnW := u.scale(92)
	btnH := u.scale(32)
	btnRc := rect{
		Left:   w - padX - btnW,
		Top:    h - u.scale(22) - btnH,
		Right:  w - padX,
		Bottom: h - u.scale(22),
	}
	u.mu.Lock()
	u.cancelRect = btnRc
	u.mu.Unlock()

	btnColor := colBtnBg
	if hover && !canceled {
		btnColor = colBtnHover
	}
	fillRoundRect(memDC, btnRc.Left, btnRc.Top, btnRc.Right, btnRc.Bottom, u.scale(6), btnColor, colBtnBorder)
	fBtn := u.makeFont(9, fwSemiBold)
	_, _, _ = procSelectObject.Call(memDC, fBtn)
	if canceled {
		_, _, _ = procSetTextColor.Call(memDC, uintptr(colTextMuted))
	} else {
		_, _, _ = procSetTextColor.Call(memDC, uintptr(colTextPrimary))
	}
	drawText(memDC, "Cancel", &btnRc, dtCenter|dtVCenter|dtSingleLine|dtNoPrefix)
	_, _, _ = procSelectObject.Call(memDC, oldFont)
	_, _, _ = procDeleteObject.Call(fBtn)

	_, _, _ = procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, srcCopy)
}

func fillRoundRect(hdc uintptr, l, t, r, b, radius int32, fillCol, borderCol uint32) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(fillCol))
	pen, _, _ := procCreatePen.Call(psSolid, 1, uintptr(borderCol))
	oldBrush, _, _ := procSelectObject.Call(hdc, brush)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	_, _, _ = procRoundRect.Call(hdc, uintptr(l), uintptr(t), uintptr(r), uintptr(b), uintptr(radius), uintptr(radius))
	_, _, _ = procSelectObject.Call(hdc, oldBrush)
	_, _, _ = procSelectObject.Call(hdc, oldPen)
	_, _, _ = procDeleteObject.Call(brush)
	_, _, _ = procDeleteObject.Call(pen)
}

func drawText(hdc uintptr, text string, rc *rect, flags uintptr) {
	u16, err := syscall.UTF16FromString(text)
	if err != nil || len(u16) == 0 {
		return
	}
	_, _, _ = procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(rc)), flags)
}

func (u *winProgressUI) SetTitle(title string) {
	u.mu.Lock()
	u.title = title
	hwnd := u.hwnd
	u.mu.Unlock()
	if hwnd != 0 && !u.closed.Load() {
		if ptr, err := syscall.UTF16PtrFromString(title); err == nil {
			_, _, _ = procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(ptr)))
		}
	}
}

func (u *winProgressUI) SetStatus(headline, detail string) {
	u.mu.Lock()
	u.headline = headline
	u.detail = detail
	hwnd := u.hwnd
	u.mu.Unlock()
	if hwnd != 0 && !u.closed.Load() {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppUpdate, 0, 0)
	}
}

func (u *winProgressUI) SetProgress(fraction float64) {
	u.mu.Lock()
	u.progress = fraction
	hwnd := u.hwnd
	u.mu.Unlock()
	if hwnd != 0 && !u.closed.Load() {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppUpdate, 0, 0)
	}
}

func (u *winProgressUI) ShowError(title, message string) {
	showErrorDialog(title, message)
}

func (u *winProgressUI) Canceled() bool {
	return u.canceled.Load()
}

func (u *winProgressUI) Close() {
	if !u.closed.CompareAndSwap(false, true) {
		return
	}
	u.mu.Lock()
	hwnd := u.hwnd
	u.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppClose, 0, 0)
		<-u.done
	}
}

func showErrorDialog(title, message string) {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	mPtr, _ := syscall.UTF16PtrFromString(message)
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbOK|mbIconError)
}
