// Package engine implements the MEE216 locked-data format: key derivation, the
// 16-layer cascade and the stream container. It never touches the file system.
package engine

import "errors"

// Errors callers can match with errors.Is. Their text is shown to users.
var (
	ErrNotMEE216          = errors.New("this is not a MEE216 locked file")
	ErrUnsupportedVersion = errors.New("this file was made by a newer version of MEE216; please update")
	ErrWrongCredentials   = errors.New("wrong password, keyfile or recovery key (or the file's header is damaged)")
	ErrCorrupted          = errors.New("this file is damaged or has been tampered with")
	ErrKeyfileRequired    = errors.New("this file also needs its keyfile")
	ErrNoRecovery         = errors.New("this file was locked without a recovery key")
	ErrPasswordRequired   = errors.New("a password is required")
	ErrBadRecoveryKey     = errors.New("that recovery key is mistyped or incomplete")
)
