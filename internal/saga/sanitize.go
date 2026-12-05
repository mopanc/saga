package saga

import (
	"os"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// sanitizeFTSQuery converts arbitrary user input into a safe FTS5 MATCH
// expression, aligned with the unicode61 tokenizer (which splits on every
// non-alphanumeric rune). Each surviving token is wrapped in double quotes
// and joined by OR for broad recall.
//
// Stopwords are dropped too (see isStopword): joined by OR, a word like "chat"
// or "vamos" matches most of the store and decides the ranking on its own.
//
// FTS5 reserved keywords (AND, OR, NOT, NEAR) are dropped to avoid syntax
// confusion when the user types them as terms. Returns "" when no usable
// tokens remain — callers must short-circuit and return zero results.
//
// This corrects the v1 bug where queries were tokenised differently from
// stored text (hyphen-stripped vs hyphen-split), causing valid matches to
// silently miss.
func sanitizeFTSQuery(input string) string {
	var tokens []string
	var cur []rune
	flush := func() {
		if len(cur) == 0 {
			return
		}
		tok := string(cur)
		cur = cur[:0]
		switch strings.ToUpper(tok) {
		case "AND", "OR", "NOT", "NEAR":
			return
		}
		if isStopword(tok) {
			return
		}
		tokens = append(tokens, `"`+tok+`"`)
	}
	for _, r := range input {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur = append(cur, r)
		} else {
			flush()
		}
	}
	flush()
	return strings.Join(tokens, " OR ")
}

// isStopword reports whether tok carries no topic: Portuguese and English
// function words, the conversational filler that opens most prompts to a
// coding agent ("ok chat vamos ver..."), and generic request verbs
// ("corrigir", "resolver", "outro") that field notes share with almost any
// prompt. Field data (2026-12): on the prompt
// "ok chat vamos ver mais esta issue critica do backend" the three topics
// recalled matched on the filler, and none was about the backend in question.
//
// Comparison is case- and accent-insensitive, as the FTS tokenizer is
// (unicode61 remove_diacritics 2).
func isStopword(tok string) bool {
	_, ok := stopwords[foldToken(tok)]
	return ok
}

// foldToken lowercases s and strips diacritics, matching the FTS tokenizer
// (unicode61 remove_diacritics 2), so "Sessão" and "sessao" compare equal.
func foldToken(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}

// splitTokens splits s on every rune that is not a letter or digit, as the
// FTS tokenizer does.
func splitTokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// queryTerms returns the distinct folded terms of a query that recall searches
// on: what sanitizeFTSQuery keeps, folded.
func queryTerms(input string) []string {
	seen := map[string]bool{}
	var terms []string
	for _, tok := range splitTokens(input) {
		switch strings.ToUpper(tok) {
		case "AND", "OR", "NOT", "NEAR":
			continue
		}
		if isStopword(tok) {
			continue
		}
		f := foldToken(tok)
		if !seen[f] {
			seen[f] = true
			terms = append(terms, f)
		}
	}
	return terms
}

// termCoverage counts how many of terms appear as whole tokens in the note at
// path (frontmatter included, so title and synonyms count). Returns 0 when the
// file cannot be read.
func termCoverage(terms []string, path string) int {
	content, err := os.ReadFile(path) // #nosec G304 -- path is from saga's own topic_index DB
	if err != nil {
		return 0
	}
	present := map[string]bool{}
	for _, tok := range splitTokens(string(content)) {
		present[foldToken(tok)] = true
	}
	n := 0
	for _, t := range terms {
		if present[t] {
			n++
		}
	}
	return n
}

//nolint:misspell // Portuguese words, not English misspellings ("eles").
var stopwords = func() map[string]struct{} {
	words := strings.Fields(`
		a o as os um uma uns umas de do da dos das em no na nos nas por para pra
		pro com sem sobre e ou mas que se nao sim ja ate isto isso aquilo este
		esta estes estas esse essa esses essas aquele aquela aqui ali la ca entao
		tambem como quando onde porque pq qual quais quem eu tu ele ela voces
		eles elas me te lhe meu minha teu tua seu sua nosso nossa ser estar ter
		foi era sao estou estamos tem temos vai vamos ver faz fazer podes pode
		preciso quero queres consegues acho achas agora depois antes ainda so
		mais menos muito pouco tudo nada algo coisa coisas bem bom ok okay chat
		siga certo pois ola obrigado fica ficou
		corrigir resolver mudar alterar tentar olhar analisar explicar ajudar
		rever continuar seguir voltar avancar mostrar dizer perceber entender
		outro outra outros outras problema questao parte isso
		fix check look help try change make show tell keep going another other
		the an and or but of to in on at for with from by is are was were be been
		it this that these those i you he she we they my your our can could would
		should will do does did have has had please lets let just also what how
		why when where which who yes after before during about into over under than then
	`)
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}()
