package main

import (
	"context"
	"image"
	"math"
	"runtime"
	"slices"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"octact/core/ports"
)

// WinRT ABI from Windows.Media.Ocr.h, Windows.Globalization.h,
// Windows.Security.Cryptography.h, Windows.Graphics.Imaging.h and asyncinfo.h.
// Use the same IUnknown/IInspectable vtable helpers as UI Automation. No
// PowerShell, clipboard, image files or persistent engine instance.
var (
	winRT           = syscall.NewLazyDLL("combase.dll")
	deleteHString   = winRT.NewProc("WindowsDeleteString")
	rawHString      = winRT.NewProc("WindowsGetStringRawBuffer")
	copyHString     = kernel.NewProc("RtlMoveMemory")
	ocrStatics      = syscall.GUID{Data1: 0x5bffa85a, Data2: 0x3384, Data3: 0x3540, Data4: [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xd4, 0x28, 0xa8}}
	languageFactory = syscall.GUID{Data1: 0x9b0252ac, Data2: 0x0c27, Data3: 0x44f8, Data4: [8]byte{0xb7, 0x92, 0x97, 0x93, 0xfb, 0x66, 0xc6, 0x3e}}
	bufferStatics   = syscall.GUID{Data1: 0x320b7e22, Data2: 0x3cb0, Data3: 0x4cdf, Data4: [8]byte{0x86, 0x63, 0x1d, 0x28, 0x91, 0x00, 0x65, 0xeb}}
	bitmapStatics   = syscall.GUID{Data1: 0xdf0385db, Data2: 0x672f, Data3: 0x4a9d, Data4: [8]byte{0x80, 0x6e, 0xc2, 0x44, 0x2f, 0x34, 0x3e, 0x86}}
	asyncInfo       = syscall.GUID{Data1: 0x36, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

func newHString(s string) uintptr {
	var h uintptr
	hr, _, _ := winRT.NewProc("WindowsCreateString").Call(uintptr(unsafe.Pointer(wideText(s))), uintptr(len(s)), uintptr(unsafe.Pointer(&h))) // ASCII constants only
	if int32(hr) < 0 {
		return 0
	}
	return h
}

func winRTFactory(name string, iid *syscall.GUID) *automation {
	h := newHString(name)
	if h == 0 {
		return nil
	}
	defer deleteHString.Call(h)
	var factory *automation
	hr, _, _ := winRT.NewProc("RoGetActivationFactory").Call(h, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 {
		return nil
	}
	return factory
}

func grayBitmap(im *image.Gray) *automation {
	buffers := winRTFactory("Windows.Security.Cryptography.CryptographicBuffer", &bufferStatics)
	if buffers == nil {
		return nil
	}
	defer buffers.release()
	var buffer *automation
	if !buffers.call(9, uintptr(len(im.Pix)), uintptr(unsafe.Pointer(&im.Pix[0])), uintptr(unsafe.Pointer(&buffer))) || buffer == nil {
		return nil
	}
	defer buffer.release()
	bitmaps := winRTFactory("Windows.Graphics.Imaging.SoftwareBitmap", &bitmapStatics)
	if bitmaps == nil {
		return nil
	}
	defer bitmaps.release()
	const gray8 = 62
	return bitmaps.get(9, uintptr(unsafe.Pointer(buffer)), gray8, uintptr(im.Rect.Dx()), uintptr(im.Rect.Dy()))
}

func (platform) Recognize(ctx, lifetime context.Context, im *image.Gray, language string) (ports.OCRResult, ports.GUIError) {
	out := ports.OCRResult{Engine: "Windows.Media.Ocr", Language: language, BasicUnavailable: true}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	init := winRT.NewProc("RoInitialize")
	if init.Find() != nil {
		return out, unavailableGUI
	}
	hr, _, _ := init.Call(1) // RO_INIT_MULTITHREADED
	if int32(hr) < 0 {
		return out, unavailableGUI
	}
	defer winRT.NewProc("RoUninitialize").Call()
	ocr := winRTFactory("Windows.Media.Ocr.OcrEngine", &ocrStatics)
	if ocr == nil {
		return out, unavailableGUI
	}
	defer ocr.release()
	limit, ok := ocr.readNumber(6)
	if !ok {
		return out, unavailableGUI
	}
	if max(im.Rect.Dx(), im.Rect.Dy()) > int(limit) {
		return out, "ERR_LIMIT"
	}
	languages := winRTFactory("Windows.Globalization.Language", &languageFactory)
	if languages == nil {
		return out, unavailableGUI
	}
	defer languages.release()
	if language == "zh-CN" {
		out.Language = "zh-Hans-CN"
	}
	tag := newHString(out.Language)
	if tag == 0 {
		return out, unavailableGUI
	}
	defer deleteHString.Call(tag)
	lang := languages.get(6, tag)
	if lang == nil {
		return out, unavailableGUI
	}
	defer lang.release()
	var supported byte
	if !ocr.call(8, uintptr(unsafe.Pointer(lang)), uintptr(unsafe.Pointer(&supported))) {
		return out, unavailableGUI
	}
	if supported == 0 {
		return out, "ERR_OCR_LANGUAGE_MISSING"
	}
	var engine *automation
	if !ocr.call(9, uintptr(unsafe.Pointer(lang)), uintptr(unsafe.Pointer(&engine))) {
		return out, unavailableGUI
	}
	if engine == nil {
		return out, unavailableGUI
	}
	defer engine.release()
	out.BasicUnavailable = false
	if ctx.Err() != nil {
		return out, "ERR_CANCELLED"
	}
	bitmap := grayBitmap(im)
	if bitmap == nil {
		return out, unavailableGUI
	}
	defer bitmap.release()
	task := engine.get(6, uintptr(unsafe.Pointer(bitmap))) // RecognizeAsync
	if task == nil {
		return out, unavailableGUI
	}
	defer task.release()
	code := waitOCRTask(ctx, lifetime, func() ocrAsyncInfo {
		if info := task.get(0, uintptr(unsafe.Pointer(&asyncInfo))); info != nil {
			return info
		}
		return nil
	})
	if code != "" {
		return out, code
	}
	result := task.get(8) // IAsyncOperation.GetResults
	if result == nil {
		return out, unavailableGUI
	}
	defer result.release()
	code = readOCRWords(ctx, result, im.Rect, &out)
	return out, code
}

type ocrAsyncInfo interface {
	readNumber(slot int) (int32, bool)
	call(slot int, args ...uintptr) bool
	release()
}

// Cancel only requests cancellation. Keep the MTA, operation and node slot
// until Status confirms a terminal state. The caller has a separate deadline.
// Only shutdown can abandon a task whose state never becomes observable.
func waitOCRTask(ctx, lifetime context.Context, acquire func() ocrAsyncInfo) ports.GUIError {
	const interval = 10 * time.Millisecond
	delay := interval
	timer := time.NewTimer(interval)
	defer timer.Stop()
	var info ocrAsyncInfo
	sent := false
	for {
		if info == nil {
			info = acquire()
			if info != nil {
				defer info.release()
			}
		}
		var state int32
		var ok bool
		if info != nil {
			state, ok = info.readNumber(7) // IAsyncInfo.Status
		}
		if ok && state >= 1 && state <= 3 {
			if ctx.Err() != nil || lifetime.Err() != nil || state == 2 {
				return "ERR_CANCELLED"
			}
			if state == 3 {
				return "ERR_IO"
			}
			return ""
		}
		done := ctx.Done()
		if ctx.Err() != nil || lifetime.Err() != nil {
			if info != nil && !sent {
				// The HRESULT (including failure) says nothing about completion.
				info.call(9)
				sent = true
			}
			if lifetime.Err() != nil {
				return "ERR_CANCELLED"
			}
			done = nil // never spin on a closed request channel
		}
		if !ok || state != 0 || sent {
			delay = min(2*delay, time.Second)
		} else {
			delay = interval
		}
		timer.Reset(delay)
		select {
		case <-lifetime.Done():
			if info != nil && !sent {
				info.call(9)
			}
			return "ERR_CANCELLED"
		case <-done:
		case <-timer.C:
		}
	}

}

// Iterate IVectorView<T>, releasing each reference before advancing.
func ocrItems(ctx context.Context, v *automation, visit func(*automation) ports.GUIError) ports.GUIError {
	if v == nil {
		return unavailableGUI
	}
	defer v.release()
	n := v.number(7)
	if n < 0 {
		return unavailableGUI
	}
	if n > ports.MaxOCRWords {
		return "ERR_LIMIT"
	}
	for i := int32(0); i < n; i++ {
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		item := v.get(6, uintptr(i))
		if item == nil {
			return unavailableGUI
		}
		code := visit(item)
		item.release()
		if code != "" {
			return code
		}
	}
	return ""
}

func readOCRWords(ctx context.Context, result *automation, frame image.Rectangle, out *ports.OCRResult) ports.GUIError {
	var angle *automation
	var degrees float64
	if !result.call(7, uintptr(unsafe.Pointer(&angle))) {
		return unavailableGUI
	}
	if angle != nil {
		defer angle.release()
		if !angle.call(6, uintptr(unsafe.Pointer(&degrees))) || math.IsNaN(degrees) || math.Abs(degrees) > 360 {
			return "ERR_PARSE"
		}
	}
	lineNo, bytes := 0, 0
	return ocrItems(ctx, result.get(6), func(line *automation) ports.GUIError {
		first := true
		return ocrItems(ctx, line.get(6), func(word *automation) ports.GUIError {
			if len(out.Words) >= ports.MaxOCRWords {
				return "ERR_LIMIT"
			}
			var rect [4]float32
			var h uintptr
			if !word.call(6, uintptr(unsafe.Pointer(&rect))) || !word.call(7, uintptr(unsafe.Pointer(&h))) || h == 0 {
				return unavailableGUI
			}
			defer deleteHString.Call(h)
			var n uint32
			p, _, _ := rawHString.Call(h, uintptr(unsafe.Pointer(&n)))
			if n == 0 || p == 0 {
				return "ERR_PARSE"
			}
			if n > 16384 {
				return "ERR_LIMIT"
			}
			units := make([]uint16, n)
			copyHString.Call(uintptr(unsafe.Pointer(&units[0])), p, uintptr(n)*2)
			if slices.Contains(units, 0) {
				return "ERR_ENCODING"
			}
			text := string(utf16.Decode(units))
			bytes += len(text)
			if bytes > 64<<10 {
				return "ERR_LIMIT"
			}
			if first {
				lineNo++
				first = false
			}
			box := ocrBox(rect, frame, degrees)
			if box.Empty() {
				return "ERR_PARSE"
			}
			out.Words = append(out.Words, ports.OCRWord{Line: lineNo, Text: text, Box: ports.Rect{X: box.Min.X, Y: box.Min.Y, Width: box.Dx(), Height: box.Dy()}})
			return ""
		})
	})
}

// OcrWord.BoundingRect is in the deskewed frame. Rotate all four edges
// clockwise about the original center before rounding the envelope outward.
func ocrBox(rect [4]float32, frame image.Rectangle, degrees float64) image.Rectangle {
	sin, cos := math.Sincos(degrees * math.Pi / 180)
	cx, cy := float64(frame.Dx())/2, float64(frame.Dy())/2
	l, t, r, b := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, u := range []float32{rect[0], rect[0] + rect[2]} {
		for _, v := range []float32{rect[1], rect[1] + rect[3]} {
			x, y := float64(u)-cx, float64(v)-cy
			px, py := cx+x*cos-y*sin, cy+x*sin+y*cos
			l, t, r, b = min(l, px), min(t, py), max(r, px), max(b, py)
		}
	}
	return image.Rect(int(math.Floor(l)), int(math.Floor(t)), int(math.Ceil(r)), int(math.Ceil(b))).Intersect(frame)
}
