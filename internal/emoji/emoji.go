// Package emoji finds emoji by description.
//
// emoji.tsv is made from Unicode's emoji-test.txt and the English CLDR
// annotations. © Unicode, Inc., under the Unicode License v3
// (https://www.unicode.org/license.txt).
package emoji

import (
	_ "embed"
	"slices"
	"strings"
)

//go:embed emoji.tsv
var data string

type Emoji struct {
	Text  string // without variation selectors, as reactions need it
	Full  string // as it should appear in a message
	Group string
	Name  string
	words []string // of the name
	keys  []string // other words that describe it
}

// All lists every emoji in Unicode's order.
var All = load()

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return strings.ContainsRune(" ,:-“”()", r) })
}

func load() []Emoji {
	var out []Emoji
	for line := range strings.Lines(data) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(f) == 4 {
			out = append(out, Emoji{strings.ReplaceAll(f[0], "\ufe0f", ""), f[0], f[1], f[2], words(f[2]), words(f[3])})
		}
	}
	return out
}

// Search returns the emoji described by every word of the query, best first.
func Search(query string) []Emoji {
	want := words(query)
	if len(want) == 0 {
		return nil
	}
	type hit struct {
		Emoji
		score int
	}
	var hits []hit
	for _, e := range All {
		total := 0
		for _, w := range want {
			best := 0
			for i, list := range [][]string{e.keys, e.words} {
				for _, have := range list {
					switch {
					case have == w:
						best = max(best, 5+i)
					case strings.HasPrefix(have, w):
						best = max(best, 2+i)
					}
				}
			}
			if best == 0 {
				total = 0
				break
			}
			total += best
		}
		if total == 0 {
			continue
		}
		if strings.EqualFold(e.Name, strings.TrimSpace(query)) {
			total += 10
		}
		hits = append(hits, hit{e, total})
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	out := make([]Emoji, len(hits))
	for i, h := range hits {
		out[i] = h.Emoji
	}
	return out
}
