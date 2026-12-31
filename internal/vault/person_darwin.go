package vault

import (
	"context"
	"errors"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var la struct {
	once sync.Once
	err  error
}

// policy 2 is LAPolicyDeviceOwnerAuthentication: Touch ID or Apple Watch, with the Mac's password as the way out.
const policy = 2

func laContext() (objc.ID, error) {
	la.once.Do(func() {
		for _, f := range []string{"Foundation", "LocalAuthentication"} {
			if _, err := purego.Dlopen("/System/Library/Frameworks/"+f+".framework/"+f, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
				la.err = err
			}
		}
	})
	if la.err != nil {
		return 0, la.err
	}
	return objc.ID(objc.GetClass("LAContext")).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init")), nil
}

func canAsk() bool {
	c, err := laContext()
	if err != nil || c == 0 {
		return false
	}
	defer c.Send(objc.RegisterName("release"))
	return objc.Send[bool](c, objc.RegisterName("canEvaluatePolicy:error:"), policy, uintptr(0))
}

func askPerson(ctx context.Context, what string) error {
	c, err := laContext()
	if err != nil {
		return err
	}
	defer c.Send(objc.RegisterName("release"))
	text := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), what+"\x00")
	done := make(chan bool, 1)
	block := objc.NewBlock(func(_ objc.Block, ok bool, _ objc.ID) { done <- ok })
	defer block.Release()
	c.Send(objc.RegisterName("evaluatePolicy:localizedReason:reply:"), policy, text, block)
	select {
	case ok := <-done:
		if !ok {
			return errors.New("not confirmed on this Mac")
		}
		return nil
	case <-ctx.Done():
		c.Send(objc.RegisterName("invalidate"))
		<-done
		return ctx.Err()
	}
}
