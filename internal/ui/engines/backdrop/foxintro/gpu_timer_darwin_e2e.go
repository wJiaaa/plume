//go:build e2e && darwin

package foxintro

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework Metal -framework Foundation -framework AppKit -framework CoreGraphics

#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#import <Metal/Metal.h>
#include <dlfcn.h>
#include <objc/runtime.h>
#include <os/lock.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <unistd.h>

static os_unfair_lock gFoxPerfLock = OS_UNFAIR_LOCK_INIT;
static atomic_bool gFoxPerfInstalled = false;
static atomic_bool gFoxPerfEnabled = false;
static atomic_int gFoxPerfPending = 0;
static double gFoxPerfFrameSec = 0.0;
static int gFoxPerfFrameCBs = 0;
static IMP gFoxPerfOrigCommit = NULL;

static void foxPerfHookCommit(id<MTLCommandBuffer> self, SEL _cmd) {
	if (atomic_load(&gFoxPerfEnabled)) {
		atomic_fetch_add(&gFoxPerfPending, 1);
		[self addCompletedHandler:^(id<MTLCommandBuffer> cb) {
			double start = cb.GPUStartTime;
			double end = cb.GPUEndTime;
			double dt = (end > start) ? (end - start) : 0.0;
			os_unfair_lock_lock(&gFoxPerfLock);
			gFoxPerfFrameSec += dt;
			gFoxPerfFrameCBs += 1;
			os_unfair_lock_unlock(&gFoxPerfLock);
			atomic_fetch_sub(&gFoxPerfPending, 1);
		}];
	}
	((void (*)(id, SEL))gFoxPerfOrigCommit)(self, _cmd);
}

static int foxPerfInstallMetalHook(void) {
	if (atomic_load(&gFoxPerfInstalled)) {
		return 1;
	}
	@autoreleasepool {
		id<MTLDevice> dev = MTLCreateSystemDefaultDevice();
		if (!dev) {
			return 0;
		}
		id<MTLCommandQueue> q = [dev newCommandQueue];
		if (!q) {
			return 0;
		}
		id<MTLCommandBuffer> cb = [q commandBuffer];
		if (!cb) {
			return 0;
		}
		Class cls = object_getClass(cb);
		SEL sel = @selector(commit);
		Method m = class_getInstanceMethod(cls, sel);
		if (!m) {
			return 0;
		}
		IMP old = method_getImplementation(m);
		if (!class_addMethod(cls, sel, (IMP)foxPerfHookCommit, method_getTypeEncoding(m))) {
			old = method_setImplementation(m, (IMP)foxPerfHookCommit);
		}
		gFoxPerfOrigCommit = old;
		atomic_store(&gFoxPerfInstalled, true);
		return 1;
	}
}

static void foxPerfSetEnabled(int on) {
	os_unfair_lock_lock(&gFoxPerfLock);
	gFoxPerfFrameSec = 0.0;
	gFoxPerfFrameCBs = 0;
	os_unfair_lock_unlock(&gFoxPerfLock);
	atomic_store(&gFoxPerfEnabled, on != 0);
}

static double foxPerfDrainFrameMs(int *outCBs) {
	// waitUntilCompleted 结束后 Metal 完成回调可能仍在队列尾端，短暂等待归零避免漏记。
	for (int i = 0; i < 2000 && atomic_load(&gFoxPerfPending) > 0; i++) {
		usleep(50);
	}
	os_unfair_lock_lock(&gFoxPerfLock);
	double sec = gFoxPerfFrameSec;
	int cbs = gFoxPerfFrameCBs;
	gFoxPerfFrameSec = 0.0;
	gFoxPerfFrameCBs = 0;
	os_unfair_lock_unlock(&gFoxPerfLock);
	if (outCBs) {
		*outCBs = cbs;
	}
	return sec * 1000.0;
}

typedef struct {
	int valid;
	int opaque;
	int ignoreMouse;
	int keyWindow;
	int visible;
	int level;
	unsigned int windowNumber;
	double alpha;
	int originX;
	int originY;
	int width;
	int height;
} foxNativeWindowInfo;

// foxInspectWindow 在主线程读取本进程自有 NSWindow 的真实透明/穿透/置顶/焦点属性。
static foxNativeWindowInfo foxInspectWindow(uintptr_t handle) {
	foxNativeWindowInfo out = {0};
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
		out.alpha = (double)[win alphaValue];
		out.originX = (int)(frame.origin.x + (frame.origin.x >= 0 ? 0.5 : -0.5));
		out.originY = (int)(frame.origin.y + (frame.origin.y >= 0 ? 0.5 : -0.5));
		out.width = (int)(frame.size.width + 0.5);
		out.height = (int)(frame.size.height + 0.5);
	}
	return out;
}

typedef CGImageRef (*foxCGWindowListCreateImageFn)(
	CGRect screenBounds,
	CGWindowListOption listOption,
	CGWindowID windowID,
	CGWindowImageOption imageOption
);

// foxCaptureOwnWindowRaw 仅通过 kCGWindowListOptionIncludingWindow 截取本进程单个窗口的
// WindowServer 合成图像（含真实 Alpha 通道），严格按 CGImage 原始像素尺寸 1:1 导出，绝不做拉伸。
static unsigned char *foxCaptureOwnWindowRaw(unsigned int windowNumber, int *outW, int *outH) {
	if (outW) *outW = 0;
	if (outH) *outH = 0;
	if (windowNumber == 0) {
		return NULL;
	}
	static foxCGWindowListCreateImageFn fn = NULL;
	static int resolved = 0;
	if (!resolved) {
		void *hCG = dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", RTLD_LAZY);
		if (hCG) {
			fn = (foxCGWindowListCreateImageFn)dlsym(hCG, "CGWindowListCreateImage");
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
		kCGWindowImageBoundsIgnoreFraming | kCGWindowImageNominalResolution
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
	CGContextDrawImage(ctx, CGRectMake(0, 0, (CGFloat)w, (CGFloat)h), img);
	CGContextRelease(ctx);
	CGImageRelease(img);
	if (outW) *outW = w;
	if (outH) *outH = h;
	return buf;
}
*/
import "C"

import (
	"fmt"
	"image"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"unsafe"
)

func initGPUHardwareTimer() bool {
	return C.foxPerfInstallMetalHook() != 0
}

func setGPUHardwareTimerEnabled(on bool) {
	if on {
		C.foxPerfSetEnabled(1)
	} else {
		C.foxPerfSetEnabled(0)
	}
}

func drainFrameGPUHardwareMs() (float64, int) {
	var cbs C.int
	ms := float64(C.foxPerfDrainFrameMs(&cbs))
	return ms, int(cbs)
}

var (
	reDeviceUtil   = regexp.MustCompile(`"Device Utilization %"=(\d+)`)
	reRendererUtil = regexp.MustCompile(`"Renderer Utilization %"=(\d+)`)
	reTilerUtil    = regexp.MustCompile(`"Tiler Utilization %"=(\d+)`)
)

func sampleGPUUtilization() string {
	_, summary := sampleGPUUtilizationPct()
	return summary
}

func sampleGPUUtilizationPct() (int, string) {
	out, err := exec.Command("ioreg", "-r", "-d", "1", "-c", "IOAccelerator").Output()
	if err != nil {
		return -1, "unknown"
	}
	s := string(out)
	dev := firstSubmatch(reDeviceUtil, s)
	ren := firstSubmatch(reRendererUtil, s)
	til := firstSubmatch(reTilerUtil, s)
	if dev == "" && ren == "" && til == "" {
		return -1, "unknown"
	}
	pct, err := strconv.Atoi(dev)
	if err != nil {
		pct = -1
	}
	return pct, fmt.Sprintf("Device=%s%% Renderer=%s%% Tiler=%s%%", dev, ren, til)
}

func firstSubmatch(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return "?"
	}
	return strings.TrimSpace(m[1])
}

type nativeWindowInfo struct {
	Valid        bool    `json:"valid"`
	Opaque       bool    `json:"opaque"`
	IgnoreMouse  bool    `json:"ignore_mouse"`
	KeyWindow    bool    `json:"key_window"`
	Visible      bool    `json:"visible"`
	Level        int     `json:"level"`
	WindowNumber uint32  `json:"window_number"`
	Alpha        float64 `json:"alpha"`
	OriginX      int     `json:"origin_x"`
	OriginY      int     `json:"origin_y"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
}

func inspectNativeWindow(handle uintptr) nativeWindowInfo {
	if handle == 0 {
		return nativeWindowInfo{}
	}
	c := C.foxInspectWindow(C.uintptr_t(handle))
	return nativeWindowInfo{
		Valid:        c.valid != 0,
		Opaque:       c.opaque != 0,
		IgnoreMouse:  c.ignoreMouse != 0,
		KeyWindow:    c.keyWindow != 0,
		Visible:      c.visible != 0,
		Level:        int(c.level),
		WindowNumber: uint32(c.windowNumber),
		Alpha:        float64(c.alpha),
		OriginX:      int(c.originX),
		OriginY:      int(c.originY),
		Width:        int(c.width),
		Height:       int(c.height),
	}
}

func captureOwnWindowByNumber(windowNumber uint32) (*image.RGBA, bool) {
	if windowNumber == 0 {
		return nil, false
	}
	var rawW, rawH C.int
	ptr := C.foxCaptureOwnWindowRaw(C.uint(windowNumber), &rawW, &rawH)
	if ptr == nil {
		return nil, false
	}
	defer C.free(unsafe.Pointer(ptr))
	w, h := int(rawW), int(rawH)
	if w <= 0 || h <= 0 {
		return nil, false
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), w*h*4)
	copy(img.Pix, src)
	return img, true
}
