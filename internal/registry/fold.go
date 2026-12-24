package registry

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

var latinFold = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ñ", "n", "ç", "c", "·", "",
)

// foldAccents lowercases s and removes Latin diacritics, precomposed or combining.
func foldAccents(s string) string {
	return latinFold.Replace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s))
}

// foldText also turns punctuation into single spaces, so that "Castilla - La Mancha" and
// "castilla la mancha" compare equal.
func foldText(s string) string {
	return strings.Join(strings.FieldsFunc(foldAccents(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// joinInitials joins adjacent single letters of a folded text, so that "S.A.", "S. A.",
// and "SA" compare equal.
func joinInitials(folded string) string {
	var b strings.Builder
	initial := false
	for i, w := range strings.Fields(folded) {
		r, size := utf8.DecodeRuneInString(w)
		single := size == len(w) && unicode.IsLetter(r)
		if i > 0 && !(initial && single) {
			b.WriteByte(' ')
		}
		b.WriteString(w)
		initial = single
	}
	return b.String()
}

// textMatcher reports whether every word of query occurs in the given texts, in any
// order. Query and texts are compared as written and with joined initials. An empty query
// matches everything.
func textMatcher(query string) func(texts ...*string) bool {
	folded := foldText(query)
	words, joined := strings.Fields(folded), strings.Fields(joinInitials(folded))
	return func(texts ...*string) bool {
		if len(words) == 0 {
			return true
		}
		var all strings.Builder
		for _, t := range texts {
			if t != nil {
				folded := foldText(*t)
				all.WriteString(folded)
				all.WriteByte('\n')
				all.WriteString(joinInitials(folded))
				all.WriteByte('\n')
			}
		}
		return containsAll(all.String(), words) || containsAll(all.String(), joined)
	}
}

func containsAll(s string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

// uninvert turns the published form "Rioja, La" into "La Rioja".
func uninvert(s string) string {
	head, tail, ok := strings.Cut(s, ",")
	if !ok {
		return s
	}
	return tail + " " + head
}

// places maps every accepted folded spelling to one key.
type places map[string]string

func newPlaces(groups ...string) places {
	p := places{}
	for _, g := range groups {
		names := strings.Split(g, "|")
		for _, n := range names {
			p[n] = names[0]
		}
	}
	return p
}

// key resolves a published or typed name: inverted, bilingual ("Alicante/Alacant"),
// unaccented, or in another official language. It returns "" for an unknown name.
func (p places) key(name string) string {
	for _, part := range append([]string{name}, strings.Split(name, "/")...) {
		for _, form := range []string{part, uninvert(part)} {
			if k, ok := p[foldText(form)]; ok {
				return k
			}
		}
	}
	return ""
}

var ccaas = newPlaces(
	"andalucia",
	"aragon",
	"asturias|principado de asturias",
	"illes balears|balears|islas baleares|baleares",
	"canarias|islas canarias",
	"cantabria",
	"castilla la mancha",
	"castilla y leon",
	"cataluna|catalunya",
	"comunitat valenciana|comunidad valenciana|valencia",
	"extremadura",
	"galicia",
	"comunidad de madrid|madrid",
	"region de murcia|murcia",
	"comunidad foral de navarra|navarra|nafarroa",
	"pais vasco|euskadi",
	"la rioja|rioja",
	"ceuta|ciudad autonoma de ceuta",
	"melilla|ciudad autonoma de melilla",
)

var provinces = newPlaces(
	"araba|alava", "albacete", "alicante|alacant", "almeria", "asturias|principado de asturias",
	"avila", "badajoz", "illes balears|balears|islas baleares|baleares", "barcelona", "bizkaia|vizcaya",
	"burgos", "caceres", "cadiz", "cantabria", "castellon|castello", "ceuta", "ciudad real", "cordoba",
	"a coruna|coruna|la coruna", "cuenca", "gipuzkoa|guipuzcoa", "girona|gerona", "granada", "guadalajara",
	"huelva", "huesca", "jaen", "leon", "lleida|lerida", "lugo", "madrid|comunidad de madrid", "malaga",
	"melilla", "murcia|region de murcia", "navarra|nafarroa|comunidad foral de navarra", "ourense|orense",
	"palencia", "las palmas|palmas", "pontevedra", "la rioja|rioja", "salamanca", "santa cruz de tenerife",
	"segovia", "sevilla", "soria", "tarragona", "teruel", "toledo", "valencia", "valladolid", "zamora", "zaragoza",
)

// placeMatcher compares place names by key. An empty query matches everything.
func placeMatcher(p places, query string) func(*string) bool {
	want := p.key(query)
	return func(s *string) bool {
		return query == "" || (s != nil && want != "" && p.key(*s) == want)
	}
}

// normalizeNIF keeps letters and digits in upper case: the workbooks contain NIFs with
// tabs and hyphens, such as "P-3000330".
func normalizeNIF(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			return r
		}
		return -1
	}, s)
}
