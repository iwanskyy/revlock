package vault

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"
)

// ErrNobody means this computer has no way to tell a person from a program.
var ErrNobody = errors.New("this computer cannot ask for a fingerprint or password. Approve in the app at revlock.app/app with a passkey")

var one sync.Mutex // one question at a time

// CanAsk says whether this computer can ask the person in front of it to confirm something.
func CanAsk(home string) bool { return !Default(home) || canAsk() }

// Person asks whoever sits at this computer to confirm, with Touch ID or their password. A program cannot answer.
// Outside the person's own Revlock folder there is nothing to protect: tests say there who answers.
func Person(ctx context.Context, home, what string) error {
	if !Default(home) {
		if os.Getenv("REVLOCK_TEST_PERSON") == "no" {
			return errors.New("not confirmed on this computer")
		}
		return nil
	}
	if !canAsk() {
		return ErrNobody
	}
	one.Lock()
	defer one.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return askPerson(ctx, what)
}
