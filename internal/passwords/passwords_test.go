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

package passwords

import (
	"strings"
	"testing"
	"unicode"
)

func TestWordList(t *testing.T) {
	if len(words) != 7776 {
		t.Fatalf("%d words", len(words))
	}
	seen := map[string]bool{}
	for _, w := range words {
		if w == "" || seen[w] || strings.ContainsAny(w, " \t\r.") {
			t.Fatalf("bad word %q", w)
		}
		seen[w] = true
	}
}

func TestPassphrase(t *testing.T) {
	a, b := Passphrase(6), Passphrase(6)
	if a == b {
		t.Fatal("repeats")
	}
	parts := strings.Split(a, ".")
	if len(parts) != 6 {
		t.Fatalf("%q", a)
	}
	if s := Estimate(a); s.Score < 3 {
		t.Fatalf("our own passphrase rated %+v", s)
	}
	if n := len(strings.Split(Passphrase(1), ".")); n != 4 {
		t.Fatalf("minimum not enforced: %d", n)
	}
}

func TestRandomPassword(t *testing.T) {
	p := Random(20)
	if len(p) != 20 || p == Random(20) {
		t.Fatalf("%q", p)
	}
	var lower, upper, digit, other bool
	for _, r := range p {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
		if strings.ContainsRune("0O1lI| ", r) {
			t.Fatalf("confusable character %q", r)
		}
	}
	if !lower || !upper || !digit || !other {
		t.Fatalf("missing a character kind: %q", p)
	}
	if len(Random(3)) != 12 {
		t.Fatal("minimum not enforced")
	}
}

func TestEstimate(t *testing.T) {
	for _, weak := range []string{"", "a", "password", "Password1!", "P@ssw0rd", "123456789012",
		"qwertyuiop", "aaaaaaaaaaaaaaaaaaaa", "abcdefghijklmnop", "iloveyou2024",
		"abababababababab", "sunshine"} {
		if s := Estimate(weak); s.Score > 1 || s.Advice == "" {
			t.Errorf("%q rated %+v", weak, s)
		}
	}
	for _, strong := range []string{"vT9#kq2!Lm8@Xz4$Wp", "orbit.velvet.cactus.mammal.pillow.thunder"} {
		if s := Estimate(strong); s.Score < 3 {
			t.Errorf("%q rated %+v", strong, s)
		}
	}
	if Estimate("abc").Label == "" {
		t.Error("no label")
	}
}
