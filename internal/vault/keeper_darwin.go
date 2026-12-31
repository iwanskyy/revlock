package vault

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// macOS ties a keychain item to the exact program that made it, and each version of Revlock is another program. So the
// items belong to the keeper, a small program that never changes (see keeper/keeper.c). It gives them to any program
// signed with Revlock's certificate, and to nobody else. Both sides ask macOS who sent each message.

//go:embed keeper/keeper
var keeperFile []byte

const (
	keeperReq  = `identifier "app.revlock.keeper" and certificate leaf = H"7413fb03dc5202529b53adc10645d76c8fe8e56e"`
	revlockReq = `identifier "app.revlock" and certificate leaf = H"7413fb03dc5202529b53adc10645d76c8fe8e56e"`
	// Signed with the Developer ID certificate of this team, whichever version it is.
	appleReq = `identifier "app.revlock" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "7K8XR24FS9"`

	opReady, opGet, opSet, opDel = 1, 2, 3, 4
	stRefused                    = 1
)

type keeperBody struct {
	Op      uint32
	Status  int32
	Quiet   uint32
	N       uint32
	Account [64]byte
	Chain   [512]byte
	Data    [256]byte
}

// The layout of mach/message.h, where everything is packed to four bytes.
type machMsg struct {
	Bits, Size, Remote, Local, Voucher uint32
	ID                                 int32
	Descriptors                        uint32
	Port, pad1, Disposition            uint32 // the disposition and the kind are the last two bytes of one word
	Body                               keeperBody
}

type machIn struct {
	machMsg
	TrailerType, TrailerSize, Seq uint32
	Sender                        [2]uint32
	Audit                         [8]uint32
	room                          [64]byte
}

var mc struct {
	once       sync.Once
	err        error
	self       uint32
	msg        func(m unsafe.Pointer, opt int32, send, rcv, name, timeout, notify uint32) int32
	allocate   func(task, right uint32, name *uint32) int32
	insert     func(task, name, poly, kind uint32) int32
	deallocate func(task, name uint32) int32
	modRefs    func(task, name, right uint32, delta int32) int32
	register   func(task uint32, ports *uint32, n uint32) int32

	attrInit func(a *uintptr) int32
	attrSet  func(a *uintptr, flags int16) int32
	attrEnd  func(a *uintptr) int32
	fileInit func(f *uintptr) int32
	fileOpen func(f *uintptr, fd int32, path string, how int32, mode uint16) int32
	fileEnd  func(f *uintptr) int32
	spawn    func(pid *int32, path string, f, a *uintptr, argv, env unsafe.Pointer) int32

	guest   func(host, attrs uintptr, flags uint32, code *uintptr) int32
	codeOf  func(flags uint32, code *uintptr) int32
	require func(s uintptr, flags uint32, req *uintptr) int32
	valid   func(code uintptr, flags uint32, req uintptr) int32
	cfData  func(a uintptr, p unsafe.Pointer, n int) uintptr
	cfStr   func(a uintptr, s string, enc uint32) uintptr
	cfDict  func(a uintptr, k, v *uintptr, n int, kc, vc uintptr) uintptr
	audit   uintptr // kSecGuestAttributeAudit
	kcb     uintptr
	vcb     uintptr
}

func loadMach() error {
	mc.once.Do(func() {
		if mc.err = load(); mc.err != nil {
			return
		}
		open := func(p string) uintptr {
			l, err := purego.Dlopen(p, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil && mc.err == nil {
				mc.err = err
			}
			return l
		}
		sys := open("/usr/lib/libSystem.B.dylib")
		sec := open("/System/Library/Frameworks/Security.framework/Security")
		cf := open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
		if mc.err != nil {
			return
		}
		at := func(l uintptr, n string) uintptr {
			p, err := purego.Dlsym(l, n)
			if err != nil && mc.err == nil {
				mc.err = err
			}
			return p
		}
		self, audit := at(sys, "mach_task_self_"), at(sec, "kSecGuestAttributeAudit")
		mc.kcb, mc.vcb = at(cf, "kCFTypeDictionaryKeyCallBacks"), at(cf, "kCFTypeDictionaryValueCallBacks")
		if mc.err != nil {
			return
		}
		mc.self = **(**uint32)(unsafe.Pointer(&self))
		mc.audit = **(**uintptr)(unsafe.Pointer(&audit))
		purego.RegisterLibFunc(&mc.msg, sys, "mach_msg")
		purego.RegisterLibFunc(&mc.allocate, sys, "mach_port_allocate")
		purego.RegisterLibFunc(&mc.insert, sys, "mach_port_insert_right")
		purego.RegisterLibFunc(&mc.deallocate, sys, "mach_port_deallocate")
		purego.RegisterLibFunc(&mc.modRefs, sys, "mach_port_mod_refs")
		purego.RegisterLibFunc(&mc.register, sys, "mach_ports_register")
		purego.RegisterLibFunc(&mc.attrInit, sys, "posix_spawnattr_init")
		purego.RegisterLibFunc(&mc.attrSet, sys, "posix_spawnattr_setflags")
		purego.RegisterLibFunc(&mc.attrEnd, sys, "posix_spawnattr_destroy")
		purego.RegisterLibFunc(&mc.fileInit, sys, "posix_spawn_file_actions_init")
		purego.RegisterLibFunc(&mc.fileOpen, sys, "posix_spawn_file_actions_addopen")
		purego.RegisterLibFunc(&mc.fileEnd, sys, "posix_spawn_file_actions_destroy")
		purego.RegisterLibFunc(&mc.spawn, sys, "posix_spawn")
		purego.RegisterLibFunc(&mc.guest, sec, "SecCodeCopyGuestWithAttributes")
		purego.RegisterLibFunc(&mc.codeOf, sec, "SecCodeCopySelf")
		purego.RegisterLibFunc(&mc.require, sec, "SecRequirementCreateWithString")
		purego.RegisterLibFunc(&mc.valid, sec, "SecCodeCheckValidity")
		purego.RegisterLibFunc(&mc.cfData, cf, "CFDataCreate")
		purego.RegisterLibFunc(&mc.cfStr, cf, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&mc.cfDict, cf, "CFDictionaryCreate")
	})
	return mc.err
}

const strict = 1 << 4 // kSecCSStrictValidate

func meets(code uintptr, req string) bool {
	s := mc.cfStr(0, req, 0x08000100)
	defer kc.drop(s)
	var r uintptr
	if mc.require(s, 0, &r) != 0 {
		return false
	}
	defer kc.drop(r)
	return mc.valid(code, strict, r) == 0
}

// sentBy says whether the program that sent a message with this mark is the one that req describes.
func sentBy(mark [8]uint32, req string) bool {
	d := mc.cfData(0, unsafe.Pointer(&mark[0]), int(unsafe.Sizeof(mark)))
	defer kc.drop(d)
	k, v := mc.audit, d
	a := mc.cfDict(0, &k, &v, 1, mc.kcb, mc.vcb)
	defer kc.drop(a)
	var c uintptr
	if mc.guest(0, a, 0, &c) != 0 {
		return false
	}
	defer kc.drop(c)
	return meets(c, req)
}

func selfMeets(req string) bool {
	var c uintptr
	if loadMach() != nil || mc.codeOf(0, &c) != 0 {
		return false
	}
	defer kc.drop(c)
	return meets(c, req)
}

var (
	genuine = sync.OnceValue(func() bool { return selfMeets(revlockReq) }) // signed as versions up to 0.13 were
	byApple = sync.OnceValue(func() bool { return selfMeets(appleReq) })
)

type keeper struct {
	mu    sync.Mutex
	path  string
	chain string // another keychain than the person's own. Only for trying it out
	quiet bool   // no windows. Only for trying it out
	to    uint32 // its port, 0 while none runs
	mark  [8]uint32
	gone  chan struct{}
}

const (
	sendMsg, rcvMsg = 0x1, 0x2
	sendTimeout     = 0x10
	rcvTimeout      = 0x100
	withAudit       = 3 << 24 // trailer with the sender's audit token
	timedOut        = 0x10004003
	rightSend       = 0
	rightReceive    = 1
	moveSend        = 17
	copySend        = 19
	makeSend        = 20
	complexMsg      = 0x80000000
)

func newPort() (p uint32, err error) {
	if e := mc.allocate(mc.self, rightReceive, &p); e != 0 {
		return 0, fmt.Errorf("mach_port_allocate: %d", e)
	}
	return p, nil
}

func closePort(p uint32) { mc.modRefs(mc.self, p, rightReceive, -1) }

// receive waits for a message for as long as the keeper lives. A person may have to unlock the keychain meanwhile.
func receive(on uint32, gone <-chan struct{}, limit time.Duration) (*machIn, error) {
	for end := time.Now().Add(limit); ; {
		m := &machIn{}
		e := mc.msg(unsafe.Pointer(m), rcvMsg|rcvTimeout|withAudit, 0, uint32(unsafe.Sizeof(*m)), on, 250, 0)
		if e == 0 {
			if m.Size != uint32(unsafe.Sizeof(m.machMsg)) || m.Bits&complexMsg == 0 || m.Descriptors != 1 {
				continue
			}
			return m, nil
		}
		if e != timedOut {
			return nil, fmt.Errorf("mach_msg: %#x", e)
		}
		select {
		case <-gone:
			return nil, errKeeperGone
		default:
		}
		if limit > 0 && time.Now().After(end) {
			return nil, errors.New("the keeper of the key does not answer")
		}
	}
}

var errKeeperGone = errors.New("the keeper of the key ended")

// start runs the keeper and makes sure that it is the real one before anything is said to it.
func (k *keeper) start() error {
	if b, err := os.ReadFile(k.path); err != nil || !bytes.Equal(b, keeperFile) {
		if err := replace(k.path, keeperFile); err != nil {
			return err
		}
	}
	if err := os.Chmod(k.path, 0o700); err != nil {
		return err
	}
	up, err := newPort()
	if err != nil {
		return err
	}
	defer closePort(up)
	if e := mc.insert(mc.self, up, up, makeSend); e != 0 {
		return fmt.Errorf("mach_port_insert_right: %d", e)
	}
	defer mc.deallocate(mc.self, up)
	// What a process registers here is handed to the programs it starts.
	if e := mc.register(mc.self, &up, 1); e != 0 {
		return fmt.Errorf("mach_ports_register: %d", e)
	}
	p, err := spawn(k.path)
	var none uint32
	mc.register(mc.self, &none, 0)
	if err != nil {
		return err
	}
	gone := make(chan struct{})
	go func() { p.Wait(); close(gone) }()
	for {
		m, err := receive(up, gone, 20*time.Second)
		if err != nil {
			p.Kill()
			return err
		}
		if m.Body.Op == opReady && sentBy(m.Audit, keeperReq) {
			k.to, k.mark, k.gone = m.Port, m.Audit, gone
			return nil
		}
		mc.deallocate(mc.self, m.Port) // from somebody else who was started in the same moment
	}
}

// spawn starts a program with nothing but itself: no arguments, no environment, no open files. It is not os/exec, because
// that forks first, and the port is lost on the way.
func spawn(path string) (*os.Process, error) {
	var attr, files uintptr
	mc.attrInit(&attr)
	defer mc.attrEnd(&attr)
	mc.attrSet(&attr, 0x4000) // POSIX_SPAWN_CLOEXEC_DEFAULT
	mc.fileInit(&files)
	defer mc.fileEnd(&files)
	for fd := range int32(3) {
		mc.fileOpen(&files, fd, "/dev/null", int32(os.O_RDWR), 0)
	}
	name, _ := syscall.BytePtrFromString(path)
	argv, env := [2]*byte{name}, [1]*byte{}
	var pid int32
	if e := mc.spawn(&pid, path, &files, &attr, unsafe.Pointer(&argv), unsafe.Pointer(&env)); e != 0 {
		return nil, fmt.Errorf("%s: %w", path, syscall.Errno(e))
	}
	return os.FindProcess(int(pid))
}

func (k *keeper) stop() {
	if k.to != 0 {
		mc.deallocate(mc.self, k.to)
		k.to = 0
	}
}

func (k *keeper) ask(op uint32, account string, v []byte) ([]byte, error) {
	if err := loadMach(); err != nil {
		return nil, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	b := keeperBody{Op: op, N: uint32(len(v))}
	if len(v) > len(b.Data) || len(account) >= len(b.Account) || len(k.chain) >= len(b.Chain) {
		return nil, errors.New("too long for the keychain")
	}
	copy(b.Data[:], v)
	copy(b.Account[:], account)
	copy(b.Chain[:], k.chain)
	if k.quiet {
		b.Quiet = 1
	}
	var out *keeperBody
	var err error
	for range 2 { // it ends when nobody asks for a while, maybe just now
		if out, err = k.once(&b); !errors.Is(err, errKeeperGone) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	switch {
	case out.Status == 0 && out.N <= uint32(len(out.Data)):
		return append([]byte(nil), out.Data[:out.N]...), nil
	case out.Status == notFound:
		return nil, errNone
	case out.Status == stRefused:
		return nil, errors.New("this copy of Revlock is not signed by its maker, so it does not get the key to your data. Install the one from revlock.app")
	}
	return nil, fmt.Errorf("the keychain did not give Revlock its key (%d): unlock it and try again", out.Status)
}

func (k *keeper) once(b *keeperBody) (*keeperBody, error) {
	if k.to != 0 {
		select {
		case <-k.gone:
			k.stop()
		default:
		}
	}
	if k.to == 0 {
		if err := k.start(); err != nil {
			return nil, err
		}
	}
	back, err := newPort()
	if err != nil {
		return nil, err
	}
	defer closePort(back)
	m := machMsg{Bits: copySend | complexMsg, Remote: k.to, Descriptors: 1, Port: back, Disposition: makeSend << 16, Body: *b}
	m.Size = uint32(unsafe.Sizeof(m))
	if e := mc.msg(unsafe.Pointer(&m), sendMsg|sendTimeout, m.Size, 0, 0, 3000, 0); e != 0 {
		k.stop()
		return nil, errKeeperGone
	}
	for {
		in, err := receive(back, k.gone, 0)
		if err != nil {
			k.stop()
			return nil, err
		}
		if in.Port != 0 {
			mc.deallocate(mc.self, in.Port)
		}
		if in.Audit == k.mark {
			return &in.Body, nil
		}
	}
}

// --- what the vault uses ---

var keep = &keeper{}

func keeperIn(home string) {
	keep.mu.Lock()
	defer keep.mu.Unlock()
	if keep.path == "" {
		keep.path = filepath.Join(home, "keeper")
	}
}

// ownGet reads an item. What an earlier version put into the keychain itself is handed to the keeper once, and stays
// where it was, so nothing is lost if that goes wrong.
func ownGet(account string) ([]byte, error) {
	if byApple() {
		return appleGet(account)
	}
	if !genuine() { // built by somebody else, who has items of their own
		b, err := kcGet(service, account)
		if errors.Is(err, errNone) && (kcHas(svcByApple, account) || kcHas(svcKeeper, account)) {
			return nil, errors.New("this copy of Revlock is not signed by its maker, so it does not get the key to your data. Install the one from revlock.app")
		}
		return b, err
	}
	b, err := keep.ask(opGet, account, nil)
	if !errors.Is(err, errNone) {
		return b, err
	}
	if b, err = kcGet(service, account); err != nil {
		return nil, err
	}
	if _, err := keep.ask(opSet, account, b); err != nil {
		return nil, err
	}
	if got, err := keep.ask(opGet, account, nil); err != nil || !bytes.Equal(got, b) {
		return nil, errors.New("the keychain did not keep the key")
	}
	return b, nil
}

// appleGet takes over once what the keeper or an early version has. macOS asks the person about that one time, and the old
// item stays where it was.
func appleGet(account string) ([]byte, error) {
	b, err := kcGet(svcByApple, account)
	for _, old := range []string{svcKeeper, service} {
		if !errors.Is(err, errNone) {
			return b, err
		}
		if b, err = kcGet(old, account); err == nil {
			if err = kcSet(svcByApple, account, b); err != nil {
				return nil, err
			}
			if got, err := kcGet(svcByApple, account); err != nil || !bytes.Equal(got, b) {
				return nil, errors.New("the keychain did not keep the key")
			}
		}
	}
	return b, err
}

func ownSet(account string, v []byte) error {
	if byApple() {
		return kcSet(svcByApple, account, v)
	}
	if !genuine() {
		return kcSet(service, account, v)
	}
	_, err := keep.ask(opSet, account, v)
	return err
}
