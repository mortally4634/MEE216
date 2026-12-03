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

// Package passwords suggests strong passwords and judges typed ones.
package passwords

import (
	"crypto/rand"
	_ "embed"
	"math"
	"math/big"
	"slices"
	"strings"
	"unicode"
)

// words is the EFF large word list (see NOTICE.md).
//
//go:embed words.txt
var wordFile string

var words = strings.Fields(wordFile)

var wordSet = func() map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}()

const (
	separator      = "." // some list words contain hyphens
	minWords       = 4
	maxWords       = 20
	minRandom      = 12
	maxRandom      = 128
	lowerChars     = "abcdefghijkmnopqrstuvwxyz"
	upperChars     = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	digitChars     = "23456789"
	symbolChars    = "!#$%&*+-=?@^_"
	randomAlphabet = lowerChars + upperChars + digitChars + symbolChars
)

// pick returns a uniform random number below n.
func pick(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic("the system random generator failed: " + err.Error())
	}
	return int(v.Int64())
}

// Passphrase returns n random words, easy to read and type. Six words give
// about 77 bits of strength.
func Passphrase(n int) string {
	parts := make([]string, min(max(n, minWords), maxWords))
	for i := range parts {
		parts[i] = words[pick(len(words))]
	}
	return strings.Join(parts, separator)
}

// Random returns n random characters containing every kind, without look-alikes.
func Random(n int) string {
	n = min(max(n, minRandom), maxRandom)
	b := make([]byte, n)
	for {
		for i := range b {
			b[i] = randomAlphabet[pick(len(randomAlphabet))]
		}
		s := string(b)
		if strings.ContainsAny(s, lowerChars) && strings.ContainsAny(s, upperChars) &&
			strings.ContainsAny(s, digitChars) && strings.ContainsAny(s, symbolChars) {
			return s
		}
	}
}

// Strength is a judgement of a password. It is a guide, not a guarantee.
type Strength struct {
	Score  int // 0 (very weak) to 4 (excellent)
	Label  string
	Advice string
}

var common = []string{
	"password", "passw0rd", "123456", "qwerty", "azerty", "letmein", "welcome", "admin",
	"iloveyou", "monkey", "dragon", "sunshine", "princess", "football", "baseball",
	"shadow", "master", "superman", "batman", "trustno", "starwars", "whatever",
	"freedom", "secret", "login", "abc123", "111111", "000000", "computer", "michael",
	"jennifer", "charlie", "hunter", "summer", "winter", "pokemon", "ninja",
}

var leet = strings.NewReplacer("@", "a", "4", "a", "0", "o", "1", "i", "!", "i", "3", "e",
	"$", "s", "5", "s", "7", "t")

var keyboardRows = []string{"qwertyuiop", "asdfghjkl", "zxcvbnm", "1234567890",
	"abcdefghijklmnopqrstuvwxyz"}

// predictable reports whether the character at i follows obviously from the one
// before: a repeat, or the next key in a row or alphabet.
func predictable(r []rune, i int) bool {
	a, b := unicode.ToLower(r[i-1]), unicode.ToLower(r[i])
	if a == b {
		return true
	}
	pair, reverse := string([]rune{a, b}), string([]rune{b, a})
	return slices.ContainsFunc(keyboardRows, func(row string) bool {
		return strings.Contains(row, pair) || strings.Contains(row, reverse)
	})
}

func bits(pw string) float64 {
	if pw == "" {
		return 0
	}
	// A passphrase is only as strong as the number of words in it.
	fields := strings.FieldsFunc(strings.ToLower(pw), func(r rune) bool {
		return r == '.' || r == ' ' || r == '_' || r == '-'
	})
	if len(fields) >= 3 && !slices.ContainsFunc(fields, func(f string) bool { return !wordSet[f] }) {
		unique := slices.Compact(slices.Sorted(slices.Values(fields)))
		return float64(len(unique)) * math.Log2(float64(len(words)))
	}

	r := []rune(pw)
	var pool float64
	has := func(f func(rune) bool, n float64) {
		if slices.ContainsFunc(r, f) {
			pool += n
		}
	}
	has(unicode.IsLower, 26)
	has(unicode.IsUpper, 26)
	has(unicode.IsDigit, 10)
	has(func(c rune) bool { return c < 128 && !unicode.IsLetter(c) && !unicode.IsDigit(c) }, 33)
	has(func(c rune) bool { return c >= 128 }, 100)

	length := 1.0
	for i := 1; i < len(r); i++ {
		if predictable(r, i) {
			length += 0.2
		} else {
			length++
		}
	}
	// A short pattern repeated adds almost nothing.
	for size := 2; size <= len(r)/2; size++ {
		repeated := true
		for i := size; i < len(r); i++ {
			if r[i] != r[i-size] {
				repeated = false
				break
			}
		}
		if repeated {
			length = min(length, float64(size)+1)
			break
		}
	}
	total := length * math.Log2(max(pool, 2))

	// A well-known word plus decoration is among the first guesses tried.
	lower := strings.ToLower(pw)
	for _, candidate := range []string{lower, leet.Replace(lower)} {
		for _, c := range common {
			if strings.Contains(candidate, c) {
				rest := float64(max(len(r)-len(c), 0))
				total = min(total, 10+rest*3)
			}
		}
	}
	return total
}

// Estimate judges how hard a password would be to guess.
func Estimate(pw string) Strength {
	b := bits(pw)
	switch {
	case pw == "":
		return Strength{0, "Empty", "Enter a password."}
	case b < 35:
		return Strength{0, "Very weak", "This could be guessed quickly. Try the passphrase button."}
	case b < 50:
		return Strength{1, "Weak", "Make it longer. Several random words work well."}
	case b < 64:
		return Strength{2, "Fair", "Good for everyday use; a longer one is safer."}
	case b < 90:
		return Strength{3, "Strong", "Save it somewhere safe, such as a password manager."}
	default:
		return Strength{4, "Excellent", "Save it somewhere safe, such as a password manager."}
	}
}
