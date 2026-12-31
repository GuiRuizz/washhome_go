// Package i18n translates the texts the API sends to people. Portuguese is the
// source: it is written in the code and stored in the database, and it is the
// key of the dictionary of each other language.
package i18n

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/language"
)

const (
	Portuguese = "pt-BR"
	English    = "en"
)

// The first one is the default.
var matcher = language.NewMatcher([]language.Tag{language.BrazilianPortuguese, language.English})

// Match picks the language for an Accept-Language header.
func Match(header string) string {
	tags, _, err := language.ParseAcceptLanguage(header)
	if err != nil {
		return Portuguese
	}
	if _, index, _ := matcher.Match(tags...); index == 1 {
		return English
	}
	return Portuguese
}

type contextKey struct{}

// WithLanguage is for work that outlives the request, such as an e-mail.
func WithLanguage(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, contextKey{}, lang)
}

func FromContext(ctx context.Context) string {
	if lang, ok := ctx.Value(contextKey{}).(string); ok {
		return lang
	}
	return Portuguese
}

// pattern finds a text that was made from a key with %s, %d or %q.
type pattern struct {
	match *regexp.Regexp
	parts []string // the translation, around the values
}

var (
	verb     = regexp.MustCompile(`%0?\d*[sdq]`)
	patterns = compile(english)
)

func compile(dictionary map[string]string) []pattern {
	var list []pattern
	var sources []string
	for source := range dictionary {
		if verb.MatchString(source) {
			sources = append(sources, source)
		}
	}
	// Longest first: "o campo %s deve ter %s caracteres" also matches the texts
	// of "o campo %s deve ter no mínimo %s caracteres".
	slices.SortFunc(sources, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
	})
	for _, source := range sources {
		translation := dictionary[source]
		var expr strings.Builder
		for _, part := range verb.Split(source, -1) {
			if expr.Len() > 0 {
				expr.WriteString(`(.+)`)
			} else {
				expr.WriteString(`(?s)^`)
			}
			expr.WriteString(regexp.QuoteMeta(strings.ReplaceAll(part, "%%", "%")))
		}
		list = append(list, pattern{regexp.MustCompile(expr.String() + `$`), verb.Split(strings.ReplaceAll(translation, "%%", "%"), -1)})
	}
	return list
}

// T translates a text. What has no translation comes back as it is: texts
// written by people, and messages from Stripe.
func T(lang, text string) string {
	if lang != English || text == "" {
		return text
	}
	if translation, ok := english[text]; ok {
		return translation
	}
	for _, p := range patterns {
		values := p.match.FindStringSubmatch(text)
		if values == nil {
			continue
		}
		out := p.parts[0]
		for i, value := range values[1:] {
			out += T(lang, value) + p.parts[i+1]
		}
		return out
	}
	return text
}

// textFields are the JSON fields that can hold a text of the dictionary.
var textFields = map[string]bool{
	"name": true, "description": true, "title": true, "steps": true, "message": true,
	"problem": true, "note": true, "cancellationReason": true, "reviewNote": true,
}

// Data translates the texts inside a response.
func Data(lang string, data any) any {
	if lang != English {
		return data
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return data
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var tree any
	if decoder.Decode(&tree) != nil {
		return data
	}
	return walk(lang, tree, false)
}

func walk(lang string, node any, text bool) any {
	switch v := node.(type) {
	case string:
		if text {
			return T(lang, v)
		}
	case []any:
		for i := range v {
			v[i] = walk(lang, v[i], text)
		}
	case map[string]any:
		for key := range v {
			v[key] = walk(lang, v[key], textFields[key])
		}
	}
	return node
}
