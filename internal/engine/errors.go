// This file is part of "MEE216"
//
// Copyright (C) 2026 mortally4634
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version, with the HWABAG License Modifier applied.
//
// The HWABAG License Modifier requires the inclusion of an additional image (HWABAG.png)
// in the top level this software's directory tree. This content is clearly
// separable from functional elements and does not restrict user freedoms.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.
//
// Modifier text is available in LICENSE file provided with this software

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
