package admin

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"strings"
	"unicode"

	"rf4server/internal/i18n"
)

// #797 (nokia6303i), matched by category, brand and size against item_def.
// Keep admin wording separate from chat and reward messages.
//
//go:embed bait_names.json
var baitNamesJSON []byte

// Rule-only aliases and neutral wording for names shared by multiple products.
//
//go:embed bait_terms.json
var baitTermsJSON []byte

type baitTranslation struct{ Zh, En, Ru string }

func (b baitTranslation) label(lang string) string {
	if lang == "ru" {
		return b.Ru
	}
	return b.En
}

type entityNames struct {
	Fish  map[string]string `json:"fish"`
	Items map[string]string `json:"items"`
	Terms map[string]string `json:"terms"`
}

var translatedNames = loadEntityNames()

func loadEntityNames() map[string]entityNames {
	var baits, terms map[string]baitTranslation
	if err := json.Unmarshal(baitNamesJSON, &baits); err != nil {
		panic(err)
	}
	if err := json.Unmarshal(baitTermsJSON, &terms); err != nil {
		panic(err)
	}
	out := make(map[string]entityNames)
	for _, lang := range []string{"en", "ru"} {
		names := entityNames{i18n.FishNames(lang), make(map[string]string), make(map[string]string)}
		for id, bait := range baits {
			label := bait.label(lang)
			names.Items[id] = label
			if strings.HasPrefix(id, "dip_") {
				continue // Dips are catalog items, not selectable bait rules.
			}
			// Saved rules have no item ID. Never guess between distinct products.
			key := strings.ReplaceAll(bait.Zh, "\u00a0", " ")
			if prev, ok := names.Terms[key]; ok && prev != label {
				names.Terms[key] = ""
			} else {
				names.Terms[key] = label
			}
		}
		for key, term := range terms {
			names.Terms[key] = term.label(lang)
		}
		out[lang] = names
	}
	return out
}

func namesForLanguage(lang string) entityNames {
	if lang == "ja" || lang == "fr" {
		lang = "en"
	}
	if lang == "pt" {
		return portugueseEntityNames()
	}
	return translatedNames[lang] // zh keeps the original database and rule text.
}

func portugueseEntityNames() entityNames {
	var baits, terms map[string]baitTranslation
	if err := json.Unmarshal(baitNamesJSON, &baits); err != nil {
		panic(err)
	}
	if err := json.Unmarshal(baitTermsJSON, &terms); err != nil {
		panic(err)
	}
	baitPT := i18n.BaitNames("pt")
	names := entityNames{Fish: i18n.FishNames("pt"), Items: i18n.ItemNames("pt"), Terms: map[string]string{}}
	for key, text := range baitPT {
		names.Terms[strings.ReplaceAll(key, "\u00a0", " ")] = text
	}
	for id, bait := range baits {
		label := names.Items[id]
		if label == "" {
			label = baitPT[bait.Zh]
		}
		if label == "" {
			label = bait.En
		}
		names.Items[id] = label
		if strings.HasPrefix(id, "dip_") {
			continue
		}
		key := strings.ReplaceAll(bait.Zh, "\u00a0", " ")
		if prev, ok := names.Terms[key]; ok && prev != "" && prev != label {
			names.Terms[key] = ""
		} else if names.Terms[key] == "" {
			names.Terms[key] = label
		}
	}
	for key, term := range terms {
		if names.Terms[key] != "" {
			continue
		}
		if text := baitPT[key]; text != "" {
			names.Terms[key] = text
			continue
		}
		names.Terms[key] = portugueseSeriesTerm(key, term.En)
	}
	return names
}

func portugueseSeriesTerm(key, english string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(key, "\u00a0", " "))
	if stem, ok := strings.CutSuffix(trimmed, "系列饵"); ok && !containsHan(stem) {
		return "Iscas da série " + strings.TrimSpace(stem)
	}
	if stem, ok := strings.CutSuffix(trimmed, "系列"); ok && !containsHan(stem) {
		return "Série " + strings.TrimSpace(stem)
	}
	if english != "" {
		return english
	}
	if containsHan(trimmed) {
		return ""
	}
	return trimmed
}

func containsHan(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
}

func requestNames(r *http.Request) entityNames {
	lang, _ := langFromRequest(r)
	return namesForLanguage(lang)
}

// Match before SQL LIMIT. SQLite LIKE does not case-fold Cyrillic.
func translatedIDs(names map[string]string, q string) string {
	ids := []string{}
	if q != "" {
		q = strings.ToLower(q)
		for id, label := range names {
			if strings.Contains(strings.ToLower(label), q) {
				ids = append(ids, id)
			}
		}
	}
	data, _ := json.Marshal(ids)
	return string(data)
}
