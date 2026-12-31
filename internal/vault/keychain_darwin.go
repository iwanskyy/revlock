package vault

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The login keychain lets in the program that made an item and asks the person about every other one. That is what
// keeps a script or an agent running under the same account away from the master key. Since 0.11 the items belong to the
// keeper, and since 0.13.1 to the program itself when it is signed with a certificate from Apple: macOS then knows the next
// version as the same program. An item is found by its service, and each of the three owners has its own.

const (
	service    = "app.revlock"        // up to 0.10, and a Revlock that somebody built themselves
	svcKeeper  = "app.revlock.keeper" // 0.11 to 0.13
	svcByApple = "app.revlock.id"
)

// chainForTests is another keychain than the person's own.
var chainForTests uintptr

var kc struct {
	once sync.Once
	err  error
	add  func(chain uintptr, sl uint32, s string, al uint32, a string, pl uint32, p unsafe.Pointer, item *uintptr) int32
	find func(chain uintptr, sl uint32, s string, al uint32, a string, pl *uint32, p *unsafe.Pointer, item *uintptr) int32
	set  func(item uintptr, attrs uintptr, n uint32, p unsafe.Pointer) int32
	free func(attrs uintptr, p unsafe.Pointer) int32
	drop func(ref uintptr)
}

func load() error {
	kc.once.Do(func() {
		sec, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			kc.err = err
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			kc.err = err
			return
		}
		purego.RegisterLibFunc(&kc.add, sec, "SecKeychainAddGenericPassword")
		purego.RegisterLibFunc(&kc.find, sec, "SecKeychainFindGenericPassword")
		purego.RegisterLibFunc(&kc.set, sec, "SecKeychainItemModifyAttributesAndData")
		purego.RegisterLibFunc(&kc.free, sec, "SecKeychainItemFreeContent")
		purego.RegisterLibFunc(&kc.drop, cf, "CFRelease")
	})
	return kc.err
}

const notFound = -25300

var errNone = errors.New("not in the keychain")

func kcGet(service, account string) ([]byte, error) {
	if err := load(); err != nil {
		return nil, err
	}
	var n uint32
	var p unsafe.Pointer
	switch st := kc.find(chainForTests, uint32(len(service)), service, uint32(len(account)), account, &n, &p, nil); st {
	case 0:
		b := append([]byte(nil), unsafe.Slice((*byte)(p), n)...)
		kc.free(0, p)
		return b, nil
	case notFound:
		return nil, errNone
	default:
		return nil, fmt.Errorf("the keychain did not give Revlock its key (%d): unlock it, or press Always Allow when macOS asks", st)
	}
}

func kcSet(service, account string, v []byte) error {
	if err := load(); err != nil {
		return err
	}
	var item uintptr
	switch st := kc.find(chainForTests, uint32(len(service)), service, uint32(len(account)), account, nil, nil, &item); st {
	case 0:
		defer kc.drop(item)
		if st := kc.set(item, 0, uint32(len(v)), unsafe.Pointer(&v[0])); st != 0 {
			return fmt.Errorf("keychain: %d", st)
		}
		return nil
	case notFound:
		if st := kc.add(chainForTests, uint32(len(service)), service, uint32(len(account)), account, uint32(len(v)), unsafe.Pointer(&v[0]), nil); st != 0 {
			return fmt.Errorf("keychain: %d", st)
		}
		return nil
	default:
		return fmt.Errorf("keychain: %d", st)
	}
}

// kcHas says whether an item is there. That needs nobody's leave.
func kcHas(service, account string) bool {
	if load() != nil {
		return false
	}
	var item uintptr
	if kc.find(chainForTests, uint32(len(service)), service, uint32(len(account)), account, nil, nil, &item) != 0 {
		return false
	}
	kc.drop(item)
	return true
}
