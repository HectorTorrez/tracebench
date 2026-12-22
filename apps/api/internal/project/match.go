package project

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

var typography = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`, "–", "-", "—", "-", "−", "-",
	"\u200b", "", "\ufeff", "", "\u00ad", "")

// Fold drops what people type differently without meaning something else: case, Latin
// accents, curly quotes and long dashes.
func Fold(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f {
			return -1
		}
		return r
	}, norm.NFD.String(typography.Replace(s)))
	return norm.NFC.String(strings.ToLower(s))
}

var (
	// A number with its separators. The special spaces are thousands separators in Spanish.
	reDigits = regexp.MustCompile("^[0-9]+(?:[.,\u00a0\u202f\u2009][0-9]+)*")
	// 1,250 and 1.250.000,50: groups of three, and the other separator for the decimals.
	reGrouped = regexp.MustCompile("^([1-9][0-9]{0,2}(?:(?:,[0-9]{3})+|(?:\\.[0-9]{3})+|(?:[\u00a0\u202f\u2009][0-9]{3})+))(?:([.,])([0-9]+))?$")
	rePlain   = regexp.MustCompile(`^[0-9]+(?:[.,][0-9]+)?$`)
)

// amount writes a number one way: 1,250.00, 1.250 and 1250 are all "1250". It keeps
// leading zeros, which matter in codes.
func amount(s string) (string, bool) {
	whole, decimals := s, ""
	if m := reGrouped.FindStringSubmatch(s); m != nil && (m[2] == "" || !strings.Contains(m[1], m[2])) {
		whole, decimals = strings.Map(func(r rune) rune {
			if r < '0' || r > '9' {
				return -1
			}
			return r
		}, m[1]), m[3]
	} else if !rePlain.MatchString(s) {
		return s, false
	} else if i := strings.IndexAny(s, ".,"); i >= 0 {
		whole, decimals = s[:i], s[i+1:]
	}
	if decimals = strings.TrimRight(decimals, "0"); decimals != "" {
		whole += "." + decimals
	}
	return whole, true
}

type token struct {
	text   string
	number bool
	money  string // the currency symbol next to a number, on either side
}

// Languages that don't put spaces between words.
var unspaced = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar}

// tokens splits a text into words, numbers and symbols, leaving out the spaces.
func tokens(s string) []token {
	var out []token
	inWord := func(r rune) bool {
		return (unicode.IsLetter(r) || unicode.IsMark(r)) && !unicode.In(r, unspaced...)
	}
	s = Fold(s)
	spaced := false // whether a space comes before
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		switch {
		case unicode.IsSpace(r):
		case inWord(r):
			if size = strings.IndexFunc(s, func(r rune) bool { return !inWord(r) }); size < 0 {
				size = len(s)
			}
			out = append(out, token{text: s[:size]})
		case r >= '0' && r <= '9':
			size = len(reDigits.FindString(s))
			number, ok := amount(s[:size])
			// 1,2,3 is a list, and so are the times in 9:30,12:00.
			n := len(out)
			list := strings.HasPrefix(s[size:], ":") || n > 0 && out[n-1].text == ":" || n > 1 && out[n-1].text == "," && out[n-2].number && !spaced
			if comma := strings.Index(s[:size], ","); comma >= 0 && (!ok || list) {
				size = comma
				number, _ = amount(s[:size])
			}
			t := token{text: number, number: true}
			if n > 0 && unicode.Is(unicode.Sc, first(out[n-1].text)) {
				t.money, out = out[n-1].text, out[:n-1]
			}
			out = append(out, t)
		case unicode.Is(unicode.Sc, r) && len(out) > 0 && out[len(out)-1].number && out[len(out)-1].money == "" && !startsNumber(s[size:]):
			out[len(out)-1].money = s[:size]
		default:
			out = append(out, token{text: s[:size]})
		}
		s, spaced = s[size:], unicode.IsSpace(r)
	}
	return out
}

func first(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

func startsNumber(s string) bool {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	return s != "" && s[0] >= '0' && s[0] <= '9'
}

// Mentions reports whether a reply has the text, as whole words and whole numbers: 18 is
// not in $180, and "id" is not in "did". A last word of four letters or more can have
// another ending, so "refund" is in "refunded". It can't tell that "not approved" denies
// "approved".
func Mentions(reply, text string) bool {
	want, got := tokens(text), tokens(reply)
	if len(want) == 0 {
		return strings.Contains(reply, text)
	}
	for i := range max(0, len(got)-len(want)+1) {
		if slices.EqualFunc(got[i:i+len(want)], want, sameToken) {
			return true
		}
		// The last word may go on.
		last := len(want) - 1
		w, g := want[last], got[i+last]
		if !w.number && !g.number && utf8.RuneCountInString(w.text) >= 4 && strings.HasPrefix(g.text, w.text) &&
			slices.EqualFunc(got[i:i+last], want[:last], sameToken) {
			return true
		}
	}
	return false
}

func sameToken(got, want token) bool {
	if got.number && got.money != "" && got.money == want.text {
		return true // the text is only a currency symbol
	}
	if got.number != want.number || want.money != "" && got.money != want.money {
		return false
	}
	// "7" is in 007, but "007" is not in 7.
	return got.text == want.text || want.number && strings.TrimLeft(got.text, "0") == want.text
}

// ParseNumber reads a number as code writes it, or else as people do: 64, 1e3, $1,250.50.
// So 1.250 is one and a quarter, and 1,250 is a thousand and more.
func ParseNumber(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		// Exact, because long ids don't fit in a float. Zero is apart: its exponent has no limit.
		if r, ok := new(big.Rat).SetString(s); ok && f != 0 {
			return r, true
		}
		r := new(big.Rat).SetFloat64(f)
		return r, r != nil // not infinite, nor NaN
	}
	symbols := func(r rune) bool { return unicode.Is(unicode.Sc, r) || unicode.IsSpace(r) }
	s, sign := strings.TrimFunc(s, symbols), ""
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		s, sign = strings.TrimLeftFunc(rest, symbols), "-"
	}
	n, ok := amount(s)
	if !ok {
		return nil, false
	}
	return new(big.Rat).SetString(sign + n)
}

func numeric(kind string) bool { return kind == "number" || kind == "integer" }

// Match reports whether args has every wanted value. Text ignores case, accents and
// outer spaces; numbers compare by value, so 64 matches 64.0 and $1,250 matches 1250.
func (t Tool) Match(want map[string]string, args map[string]any) bool {
	for name, w := range want {
		got, ok := args[name]
		if !ok || !t.matches(name, w, got) {
			return false
		}
	}
	return true
}

func (t Tool) matches(name, want string, got any) bool {
	text, isText := got.(string)
	if !isText {
		b, err := json.Marshal(got)
		if err != nil {
			return false
		}
		text = string(b)
	}
	number := false
	switch got.(type) {
	case float64, int, json.Number:
		number = true
	}
	if number || isText && t.NumberParam(name) {
		if g, ok := ParseNumber(text); ok {
			w, ok := ParseNumber(want)
			return ok && w.Cmp(g) == 0
		}
	}
	same := func(a, b string) bool { return strings.TrimSpace(Fold(a)) == strings.TrimSpace(Fold(b)) }
	if same(text, want) {
		return true
	}
	if isText || number {
		return false
	}
	// Lists and objects, however they are spaced, or as Go prints them: what older
	// projects had to write.
	var v any
	if json.Unmarshal([]byte(want), &v) == nil {
		b, _ := json.Marshal(v)
		if same(text, string(b)) {
			return true
		}
	}
	return same(fmt.Sprint(got), want)
}

// NumberParam reports whether a parameter was declared as a number.
func (t Tool) NumberParam(name string) bool {
	return slices.ContainsFunc(t.Params, func(p Param) bool { return p.Name == name && numeric(p.Type) })
}
