//go:build e2e && darwin

// intro_capture_darwin_e2e.go 提供仅限 e2e 构建的自有窗口原生属性核验与单窗口无拉伸抓图能力（绝不截整屏、不抢焦点）。
package platform

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework CoreGraphics

#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#include <dlfcn.h>
#include <stdlib.h>

typedef struct {
	int valid;
	int opaque;
	int ignoreMouse;
	int keyWindow;
	int visible;
	int level;
	unsigned int windowNumber;
	int originX;
	int originY;
	int width;
	int height;
} plumeOwnWindowInfo;

static plumeOwnWindowInfo plumeInspectOwnWindow(uintptr_t handle) {
	plumeOwnWindowInfo out = {0};
	if (handle == 0) {
		return out;
	}
	@autoreleasepool {
		NSWindow *win = (__bridge NSWindow *)(void *)handle;
		if (!win) {
			return out;
		}
		NSRect frame = [win frame];
		out.valid = 1;
		out.opaque = [win isOpaque] ? 1 : 0;
		out.ignoreMouse = [win ignoresMouseEvents] ? 1 : 0;
		out.keyWindow = [win isKeyWindow] ? 1 : 0;
		out.visible = [win isVisible] ? 1 : 0;
		out.level = (int)[win level];
		out.windowNumber = (unsigned int)[win windowNumber];
		out.originX = (int)(frame.origin.x + (frame.origin.x >= 0 ? 0.5 : -0.5));
		out.originY = (int)(frame.origin.y + (frame.origin.y >= 0 ? 0.5 : -0.5));
		out.width = (int)(frame.size.width + 0.5);
		out.height = (int)(frame.size.height + 0.5);
	}
	return out;
}

typedef CGImageRef (*plumeCGWindowListCreateImageFn)(
	CGRect screenBounds,
	CGWindowListOption listOption,
	CGWindowID windowID,
	CGWindowImageOption imageOption
);

// plumeCaptureOwnWindowRaw 仅通过 kCGWindowListOptionIncludingWindow 抓取本进程单个自有窗口的真实合成图像，
// 绝不截整屏、绝不拉伸像素尺寸。
static unsigned char *plumeCaptureOwnWindowRaw(unsigned int windowNumber, int *outW, int *outH) {
	if (outW) *outW = 0;
	if (outH) *outH = 0;
	if (windowNumber == 0) {
		return NULL;
	}
	static plumeCGWindowListCreateImageFn fn = NULL;
	static int resolved = 0;
	if (!resolved) {
		void *hCG = dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", RTLD_LAZY);
		if (hCG) {
			fn = (plumeCGWindowListCreateImageFn)dlsym(hCG, "CGWindowListCreateImage");
		}
		resolved = 1;
	}
	if (!fn) {
		return NULL;
	}
	CGRect captureBounds = CGRectNull;
	CFArrayRef infoList = CGWindowListCopyWindowInfo(kCGWindowListOptionIncludingWindow, (CGWindowID)windowNumber);
	if (infoList) {
		if (CFArrayGetCount(infoList) > 0) {
			CFDictionaryRef dict = (CFDictionaryRef)CFArrayGetValueAtIndex(infoList, 0);
			CFDictionaryRef boundsDict = (CFDictionaryRef)CFDictionaryGetValue(dict, kCGWindowBounds);
			if (boundsDict) {
				CGRect wb = CGRectZero;
				if (CGRectMakeWithDictionaryRepresentation(boundsDict, &wb) && wb.size.width > 0 && wb.size.height > 0) {
					captureBounds = wb;
				}
			}
		}
		CFRelease(infoList);
	}
	CGImageRef img = fn(
		captureBounds,
		kCGWindowListOptionIncludingWindow,
		(CGWindowID)windowNumber,
		kCGWindowImageBoundsIgnoreFraming
	);
	if (!img) {
		return NULL;
	}
	int w = (int)CGImageGetWidth(img);
	int h = (int)CGImageGetHeight(img);
	if (w <= 0 || h <= 0) {
		CGImageRelease(img);
		return NULL;
	}
	size_t byteLen = (size_t)w * (size_t)h * 4;
	unsigned char *buf = (unsigned char *)calloc(1, byteLen);
	if (!buf) {
		CGImageRelease(img);
		return NULL;
	}
	CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	if (!cs) {
		free(buf);
		CGImageRelease(img);
		return NULL;
	}
	CGContextRef ctx = CGBitmapContextCreate(
		buf,
		(size_t)w,
		(size_t)h,
		8,
		(size_t)(w * 4),
		cs,
		kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big
	);
	CGColorSpaceRelease(cs);
	if (!ctx) {
		free(buf);
		CGImageRelease(img);
		return NULL;
	}
	CGContextSetInterpolationQuality(ctx, kCGInterpolationNone);
	CGContextDrawImage(ctx, CGRectMake(0, 0, w, h), img);
	CGContextRelease(ctx);
	CGImageRelease(img);
	if (outW) *outW = w;
	if (outH) *outH = h;
	return buf;
}

// plumeTriggerAppReopenForE2E 在当前进程内直接向 NSApp.delegate 投递 applicationShouldHandleReopen:hasVisibleWindows:，
// 用于不触碰系统输入与前台焦点的情况下验证点击 Dock 图标的真实回调链路。
static int plumeTriggerAppReopenForE2E(int hasVisibleWindows) {
	__block int ok = 0;
	void (^work)(void) = ^{
		@autoreleasepool {
			id<NSApplicationDelegate> del = [NSApp delegate];
			if (del && [del respondsToSelector:@selector(applicationShouldHandleReopen:hasVisibleWindows:)]) {
				[del applicationShouldHandleReopen:NSApp hasVisibleWindows:(hasVisibleWindows != 0)];
				ok = 1;
			}
		}
	};
	if ([NSThread isMainThread]) {
		work();
	} else {
		dispatch_sync(dispatch_get_main_queue(), work);
	}
	return ok;
}

// plumePostScreenParametersChangedForE2E 在当前进程内发送屏幕拓扑变更通知，
// 验证 MyGo OnDisplaysChanged 真实订阅链路能否立即中止开场并交回主窗口。
static void plumePostScreenParametersChangedForE2E(void) {
	void (^work)(void) = ^{
		@autoreleasepool {
			[[NSNotificationCenter defaultCenter]
				postNotificationName:NSApplicationDidChangeScreenParametersNotification
				              object:NSApp];
		}
	};
	if ([NSThread isMainThread]) {
		work();
	} else {
		dispatch_sync(dispatch_get_main_queue(), work);
	}
}
*/
import "C"

import (
	"image"
	"unsafe"
)

// NativeOwnWindowInfo 记录本进程单个原生窗口的实时只读属性，用于 e2e 验证透明性、穿透与无圆角边界。
type NativeOwnWindowInfo struct {
	Valid        bool
	Opaque       bool
	IgnoreMouse  bool
	KeyWindow    bool
	Visible      bool
	Level        int
	WindowNumber uint32
	OriginX      int
	OriginY      int
	Width        int
	Height       int
}

// InspectOwnNativeWindow 读取指定原生窗口句柄的只读属性，不修改窗口状态、不抢焦点。
func InspectOwnNativeWindow(handle uintptr) NativeOwnWindowInfo {
	raw := C.plumeInspectOwnWindow(C.uintptr_t(handle))
	return NativeOwnWindowInfo{
		Valid:        raw.valid != 0,
		Opaque:       raw.opaque != 0,
		IgnoreMouse:  raw.ignoreMouse != 0,
		KeyWindow:    raw.keyWindow != 0,
		Visible:      raw.visible != 0,
		Level:        int(raw.level),
		WindowNumber: uint32(raw.windowNumber),
		OriginX:      int(raw.originX),
		OriginY:      int(raw.originY),
		Width:        int(raw.width),
		Height:       int(raw.height),
	}
}

// CaptureOwnWindowImage 仅抓取本进程单个自有窗口（按 windowNumber）的原始像素图像，绝不截整屏、绝不拉伸。
func CaptureOwnWindowImage(winNum uint32) *image.RGBA {
	if winNum == 0 {
		return nil
	}
	var w, h C.int
	buf := C.plumeCaptureOwnWindowRaw(C.uint(winNum), &w, &h)
	if buf == nil || w <= 0 || h <= 0 {
		if buf != nil {
			C.free(unsafe.Pointer(buf))
		}
		return nil
	}
	defer C.free(unsafe.Pointer(buf))
	iw, ih := int(w), int(h)
	pix := C.GoBytes(unsafe.Pointer(buf), C.int(iw*ih*4))
	return &image.RGBA{
		Pix:    pix,
		Stride: iw * 4,
		Rect:   image.Rect(0, 0, iw, ih),
	}
}

// TriggerAppReopenForE2E 在当前进程内向应用 delegate 投递 Reopen 回调，验证点击 Dock 图标真实路径。
func TriggerAppReopenForE2E(hasVisibleWindows bool) bool {
	flag := C.int(0)
	if hasVisibleWindows {
		flag = 1
	}
	return C.plumeTriggerAppReopenForE2E(flag) != 0
}

// PostScreenParametersChangedForE2E 在当前进程内广播屏幕参数变化通知，验证 OnDisplaysChanged 真实订阅路径。
func PostScreenParametersChangedForE2E() {
	C.plumePostScreenParametersChangedForE2E()
}
