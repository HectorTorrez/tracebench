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
	reDigits  = regexp.MustCompile("^[0-9]+(?:[.,\u00a0\u202f\u2009][0-9]+)*")
	reGrouped = regexp.MustCompile("^([1-9][0-9]{0,2}(?:(?:,[0-9]{3})+|(?:\\.[0-9]{3})+|(?:[\u00a0\u202f\u2009][0-9]{3})+))(?:([.,])([0-9]+))?$")
	rePlain   = regexp.MustCompile(`^[0-9]+(?:[.,][0-9]+)?$`)
)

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
	money  string
}

var unspaced = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar}

func tokens(s string) []token {
	var out []token
	inWord := func(r rune) bool {
		return (unicode.IsLetter(r) || unicode.IsMark(r)) && !unicode.In(r, unspaced...)
	}
	s = Fold(s)
	spaced := false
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

func Mentions(reply, text string) bool {
	want, got := tokens(text), tokens(reply)
	if len(want) == 0 {
		return strings.Contains(reply, text)
	}
	for i := range max(0, len(got)-len(want)+1) {
		if slices.EqualFunc(got[i:i+len(want)], want, sameToken) {
			return true
		}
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
		return true
	}
	if got.number != want.number || want.money != "" && got.money != want.money {
		return false
	}
	return got.text == want.text || want.number && strings.TrimLeft(got.text, "0") == want.text
}

func ParseNumber(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if r, ok := new(big.Rat).SetString(s); ok && f != 0 {
			return r, true
		}
		r := new(big.Rat).SetFloat64(f)
		return r, r != nil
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
	var v any
	if json.Unmarshal([]byte(want), &v) == nil {
		b, _ := json.Marshal(v)
		if same(text, string(b)) {
			return true
		}
	}
	return same(fmt.Sprint(got), want)
}

func (t Tool) NumberParam(name string) bool {
	return slices.ContainsFunc(t.Params, func(p Param) bool { return p.Name == name && numeric(p.Type) })
}
