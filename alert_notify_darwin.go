//go:build darwin

package main

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

const (
	alertCategoryID      = "swimupstream.alert"
	alertAckActionID     = "swimupstream.alert.ack"
	alertDefaultActionID = "com.apple.UNNotificationDefaultActionIdentifier"

	nsUTF8StringEncoding        = 4
	unAuthOptions               = 1<<0 | 1<<1 | 1<<2 // badge | sound | alert
	unPresentSoundListAndBanner = 1<<1 | 1<<3 | 1<<4 // sound | list | banner
	unErrorNotificationsDenied  = 1
)

var (
	notifyInitOnce sync.Once
	objcMsgSend    uintptr
	objcPoolPush   uintptr
	objcPoolPop    uintptr

	selAlloc                 objc.SEL
	selInit                  objc.SEL
	selAutorelease           objc.SEL
	selMainBundle            objc.SEL
	selBundlePath            objc.SEL
	selInitWithBytes         objc.SEL
	selUTF8String            objc.SEL
	selLengthOfBytes         objc.SEL
	selArrayWithCapacity     objc.SEL
	selAddObject             objc.SEL
	selSetWithObject         objc.SEL
	selCurrentCenter         objc.SEL
	selSetDelegate           objc.SEL
	selSetCategories         objc.SEL
	selActionWithID          objc.SEL
	selCategoryWithID        objc.SEL
	selRequestAuth           objc.SEL
	selSetTitle              objc.SEL
	selSetBody               objc.SEL
	selSetCategoryIdentifier objc.SEL
	selSetSound              objc.SEL
	selDefaultSound          objc.SEL
	selRequestWithID         objc.SEL
	selAddRequest            objc.SEL
	selRemoveDelivered       objc.SEL
	selRemovePending         objc.SEL
	selNotification          objc.SEL
	selRequest               objc.SEL
	selIdentifier            objc.SEL
	selActionIdentifier      objc.SEL
	selDomain                objc.SEL
	selCode                  objc.SEL
	selLocalizedDescription  objc.SEL

	notifyCallbackMu sync.Mutex
	notifyOnAck      func(string)
	notifyOnOpen     func()
	notifyDelegate   objc.ID
)

func initDarwinNotifications() {
	notifyInitOnce.Do(func() {
		libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			panic(err)
		}
		_, _ = purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		_, _ = purego.Dlopen("/System/Library/Frameworks/UserNotifications.framework/UserNotifications", purego.RTLD_GLOBAL|purego.RTLD_NOW)

		objcMsgSend, err = purego.Dlsym(libObjC, "objc_msgSend")
		if err != nil {
			panic(err)
		}
		objcPoolPush, err = purego.Dlsym(libObjC, "objc_autoreleasePoolPush")
		if err != nil {
			panic(err)
		}
		objcPoolPop, err = purego.Dlsym(libObjC, "objc_autoreleasePoolPop")
		if err != nil {
			panic(err)
		}

		selAlloc = objc.RegisterName("alloc")
		selInit = objc.RegisterName("init")
		selAutorelease = objc.RegisterName("autorelease")
		selMainBundle = objc.RegisterName("mainBundle")
		selBundlePath = objc.RegisterName("bundlePath")
		selInitWithBytes = objc.RegisterName("initWithBytes:length:encoding:")
		selUTF8String = objc.RegisterName("UTF8String")
		selLengthOfBytes = objc.RegisterName("lengthOfBytesUsingEncoding:")
		selArrayWithCapacity = objc.RegisterName("arrayWithCapacity:")
		selAddObject = objc.RegisterName("addObject:")
		selSetWithObject = objc.RegisterName("setWithObject:")
		selCurrentCenter = objc.RegisterName("currentNotificationCenter")
		selSetDelegate = objc.RegisterName("setDelegate:")
		selSetCategories = objc.RegisterName("setNotificationCategories:")
		selActionWithID = objc.RegisterName("actionWithIdentifier:title:options:")
		selCategoryWithID = objc.RegisterName("categoryWithIdentifier:actions:intentIdentifiers:options:")
		selRequestAuth = objc.RegisterName("requestAuthorizationWithOptions:completionHandler:")
		selSetTitle = objc.RegisterName("setTitle:")
		selSetBody = objc.RegisterName("setBody:")
		selSetCategoryIdentifier = objc.RegisterName("setCategoryIdentifier:")
		selSetSound = objc.RegisterName("setSound:")
		selDefaultSound = objc.RegisterName("defaultSound")
		selRequestWithID = objc.RegisterName("requestWithIdentifier:content:trigger:")
		selAddRequest = objc.RegisterName("addNotificationRequest:withCompletionHandler:")
		selRemoveDelivered = objc.RegisterName("removeDeliveredNotificationsWithIdentifiers:")
		selRemovePending = objc.RegisterName("removePendingNotificationRequestsWithIdentifiers:")
		selNotification = objc.RegisterName("notification")
		selRequest = objc.RegisterName("request")
		selIdentifier = objc.RegisterName("identifier")
		selActionIdentifier = objc.RegisterName("actionIdentifier")
		selDomain = objc.RegisterName("domain")
		selCode = objc.RegisterName("code")
		selLocalizedDescription = objc.RegisterName("localizedDescription")

		if objc.GetClass("UNUserNotificationCenter") == 0 {
			return
		}
		var protocols []*objc.Protocol
		if proto := objc.GetProtocol("UNUserNotificationCenterDelegate"); proto != nil {
			protocols = append(protocols, proto)
		}
		cls, err := objc.RegisterClass("SwimUpstreamNotificationDelegate", objc.GetClass("NSObject"), protocols, nil, []objc.MethodDef{
			{
				Cmd: objc.RegisterName("userNotificationCenter:willPresentNotification:withCompletionHandler:"),
				Fn: func(_ objc.ID, _ objc.SEL, _, _ objc.ID, handler uintptr) {
					callObjCBlock(handler, unPresentSoundListAndBanner)
				},
			},
			{
				Cmd: objc.RegisterName("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:"),
				Fn: func(_ objc.ID, _ objc.SEL, _, resp objc.ID, handler uintptr) {
					var ident, action string
					withObjCPool(func() {
						req := objcSend(objcSend(resp, selNotification), selRequest)
						ident = goNSString(objcSend(req, selIdentifier))
						action = goNSString(objcSend(resp, selActionIdentifier))
					})
					notifyCallbackMu.Lock()
					onAck, onOpen := notifyOnAck, notifyOnOpen
					notifyCallbackMu.Unlock()
					switch action {
					case alertAckActionID:
						if onAck != nil && ident != "" {
							onAck(ident)
						}
					case alertDefaultActionID:
						if onOpen != nil {
							onOpen()
						}
					}
					callObjCBlock(handler)
				},
			},
		})
		if err != nil {
			panic(err)
		}
		notifyDelegate = objcSend(objcSend(objc.ID(cls), selAlloc), selInit)
	})
}

//go:uintptrescapes
func objcSend(obj objc.ID, sel objc.SEL, args ...uintptr) objc.ID {
	var callArgs [10]uintptr
	callArgs[0], callArgs[1] = uintptr(obj), uintptr(sel)
	n := copy(callArgs[2:], args)
	r, _, _ := purego.SyscallN(objcMsgSend, callArgs[:n+2]...)
	return objc.ID(r)
}

func callObjCBlock(block uintptr, args ...uintptr) {
	lit := *(**[3]uintptr)(unsafe.Pointer(&block))
	var callArgs [4]uintptr
	callArgs[0] = block
	n := copy(callArgs[1:], args)
	purego.SyscallN(lit[2], callArgs[:n+1]...)
}

func withObjCPool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool, _, _ := purego.SyscallN(objcPoolPush)
	defer purego.SyscallN(objcPoolPop, pool)
	fn()
}

func nsString(s string) objc.ID {
	b := unsafe.StringData(s)
	alloc := objcSend(objc.ID(objc.GetClass("NSString")), selAlloc)
	str := objcSend(alloc, selInitWithBytes, uintptr(unsafe.Pointer(b)), uintptr(len(s)), nsUTF8StringEncoding)
	runtime.KeepAlive(s)
	return objcSend(str, selAutorelease)
}

func goNSString(str objc.ID) string {
	if str == 0 {
		return ""
	}
	p := objcSend(str, selUTF8String)
	if p == 0 {
		return ""
	}
	n := int(objcSend(str, selLengthOfBytes, nsUTF8StringEncoding))
	return string(unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), n))
}

func nsArray(items ...objc.ID) objc.ID {
	arr := objcSend(objc.ID(objc.GetClass("NSMutableArray")), selArrayWithCapacity, uintptr(len(items)))
	for _, item := range items {
		objcSend(arr, selAddObject, uintptr(item))
	}
	return arr
}

func notificationsSupported() bool {
	if objc.GetClass("UNUserNotificationCenter") == 0 {
		return false
	}
	supported := false
	withObjCPool(func() {
		bundle := objcSend(objc.ID(objc.GetClass("NSBundle")), selMainBundle)
		path := goNSString(objcSend(bundle, selBundlePath))
		supported = strings.HasSuffix(path, ".app")
	})
	return supported
}

func unNotificationCenter() objc.ID {
	return objcSend(objc.ID(objc.GetClass("UNUserNotificationCenter")), selCurrentCenter)
}

func unNotificationError(nsErr objc.ID) error {
	if nsErr == 0 {
		return nil
	}
	domain := goNSString(objcSend(nsErr, selDomain))
	code := int(objcSend(nsErr, selCode))
	if domain == "UNErrorDomain" && code == unErrorNotificationsDenied {
		return mygo.ErrNotificationsDenied
	}
	return fmt.Errorf("%s", goNSString(objcSend(nsErr, selLocalizedDescription)))
}

type darwinAlertNotifier struct {
	mu         sync.Mutex
	authorized bool
	authWait   chan struct{}
	authErr    error
}

func newSystemAlertNotifier(onAck func(string), onOpen func()) alertNotifier {
	initDarwinNotifications()
	notifyCallbackMu.Lock()
	notifyOnAck = onAck
	notifyOnOpen = onOpen
	notifyCallbackMu.Unlock()

	if notificationsSupported() {
		withObjCPool(func() {
			center := unNotificationCenter()
			action := objcSend(objc.ID(objc.GetClass("UNNotificationAction")), selActionWithID,
				uintptr(nsString(alertAckActionID)), uintptr(nsString("我知道了")), 0)
			category := objcSend(objc.ID(objc.GetClass("UNNotificationCategory")), selCategoryWithID,
				uintptr(nsString(alertCategoryID)), uintptr(nsArray(action)), uintptr(nsArray()), 0)
			categories := objcSend(objc.ID(objc.GetClass("NSSet")), selSetWithObject, uintptr(category))
			objcSend(center, selSetCategories, uintptr(categories))
			objcSend(center, selSetDelegate, uintptr(notifyDelegate))
		})
	}
	return &darwinAlertNotifier{}
}

func (n *darwinAlertNotifier) ensureAuthorized(ctx context.Context) error {
	n.mu.Lock()
	if n.authorized {
		n.mu.Unlock()
		return nil
	}
	wait := n.authWait
	if wait == nil {
		wait = make(chan struct{})
		n.authWait = wait
		withObjCPool(func() {
			blk := objc.NewBlock(func(_ objc.Block, granted bool, nsErr objc.ID) {
				var err error
				withObjCPool(func() {
					err = unNotificationError(nsErr)
					if err == nil && !granted {
						err = mygo.ErrNotificationsDenied
					}
				})
				n.mu.Lock()
				if err == nil {
					n.authorized = true
				}
				n.authErr = err
				n.authWait = nil
				n.mu.Unlock()
				close(wait)
			})
			objcSend(unNotificationCenter(), selRequestAuth, unAuthOptions, uintptr(blk))
			blk.Release()
		})
	}
	n.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-wait:
		n.mu.Lock()
		err := n.authErr
		n.mu.Unlock()
		return err
	}
}

func (n *darwinAlertNotifier) Show(ctx context.Context, ident, title, body string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !notificationsSupported() {
		return errNotificationsUnsupported
	}
	if err := n.ensureAuthorized(ctx); err != nil {
		return err
	}
	done := make(chan error, 1)
	withObjCPool(func() {
		content := objcSend(objcSend(objcSend(objc.ID(objc.GetClass("UNMutableNotificationContent")), selAlloc), selInit), selAutorelease)
		objcSend(content, selSetTitle, uintptr(nsString(title)))
		objcSend(content, selSetBody, uintptr(nsString(body)))
		objcSend(content, selSetCategoryIdentifier, uintptr(nsString(alertCategoryID)))
		sound := objcSend(objc.ID(objc.GetClass("UNNotificationSound")), selDefaultSound)
		objcSend(content, selSetSound, uintptr(sound))
		req := objcSend(objc.ID(objc.GetClass("UNNotificationRequest")), selRequestWithID,
			uintptr(nsString(ident)), uintptr(content), 0)
		blk := objc.NewBlock(func(_ objc.Block, nsErr objc.ID) {
			var err error
			withObjCPool(func() { err = unNotificationError(nsErr) })
			done <- err
		})
		objcSend(unNotificationCenter(), selAddRequest, uintptr(req), uintptr(blk))
		blk.Release()
	})
	select {
	case <-ctx.Done():
		n.Close(ident)
		return ctx.Err()
	case err := <-done:
		return err
	}
}

func (n *darwinAlertNotifier) Close(ident string) {
	if !notificationsSupported() {
		return
	}
	withObjCPool(func() {
		center := unNotificationCenter()
		ids := nsArray(nsString(ident))
		objcSend(center, selRemoveDelivered, uintptr(ids))
		objcSend(center, selRemovePending, uintptr(ids))
	})
}
