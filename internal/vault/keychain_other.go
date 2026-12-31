//go:build !darwin

package vault

import "errors"

var errNone = errors.New("not in the keychain")

// Linux keyrings hand their items to every program of the same user, so a file only this user can read is as good.
func ownGet(string) ([]byte, error) { return nil, errNone }
func ownSet(string, []byte) error   { return errors.New("no keychain here") }
func keeperIn(string)               {}
