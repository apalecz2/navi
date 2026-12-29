package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// properNames are the day and month names nobody means as another word. "may"
// and "march" are left alone.
var properNames = map[string]bool{
	"monday": true, "tuesday": true, "wednesday": true, "thursday": true, "friday": true, "saturday": true, "sunday": true,
	"january": true, "february": true, "april": true, "june": true, "july": true, "august": true, "september": true,
	"october": true, "november": true, "december": true,
}

// Tidy gives a title the one look every title has, wherever it was typed: one
// line, single spaces, a capital first and no full stop. It never lowers a
// letter, so names and abbreviations stay as written, and it leaves a first
// word alone when its shape is deliberate, such as iPhone or navi.example.com.
func Tidy(title string) string {
	words := strings.Fields(title)
	for i, w := range words {
		bare := strings.TrimRight(w, ".,:;!?)")
		stem, _, _ := strings.Cut(strings.ReplaceAll(bare, "’", "'"), "'")
		switch {
		case i == 0 && !deliberate(bare), stem == "i", properNames[stem]:
			words[i] = capital(w)
		}
	}
	t := strings.Join(words, " ")
	if n := len(words); n > 0 {
		last := words[n-1]
		if strings.HasSuffix(last, ".") && strings.Count(last, ".") == 1 && len(last) > 1 {
			t = strings.TrimSuffix(t, ".")
		}
	}
	return t
}

func deliberate(w string) bool {
	return strings.ContainsAny(w, "./@_") || strings.ContainsFunc(w, unicode.IsUpper)
}

// capital raises the first letter, past an opening quote or bracket.
func capital(w string) string {
	i := strings.IndexFunc(w, func(r rune) bool { return !strings.ContainsRune(`"'“‘([`, r) })
	if i < 0 {
		return w
	}
	r, n := utf8.DecodeRuneInString(w[i:])
	return w[:i] + string(unicode.ToUpper(r)) + w[i+n:]
}
