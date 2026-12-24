package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

//go:embed locales/*.json
var entityResources embed.FS

var fishCatalog = loadEntityCatalog("fish")
var itemCatalog = loadEntityCatalog("items")
var baitPortuguese = loadJSONMap("locales/baits.pt.json")
var adminItemsPortuguese = loadJSONMap("locales/admin_items.pt.json")

func loadEntityCatalog(prefix string) Catalog {
	paths, err := entityResources.ReadDir("locales")
	if err != nil {
		panic(err)
	}
	resources := map[string][]byte{}
	for _, entry := range paths {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix+".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := entityResources.ReadFile(path.Join("locales", name))
		if err != nil {
			panic(err)
		}
		language := strings.TrimSuffix(strings.TrimPrefix(name, prefix+"."), ".json")
		resources[language] = data
	}
	return MustLoad(resources)
}

func loadJSONMap(path string) map[string]string {
	data, err := entityResources.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var names map[string]string
	if err := json.Unmarshal(data, &names); err != nil {
		panic(fmt.Errorf("i18n %s: %w", path, err))
	}
	return names
}

// FishName returns a localized fish name using its stable fish_key.
// Unknown keys retain fallback, or the key itself when fallback is empty.
func FishName(language, key, fallback string) string {
	return entityName(fishCatalog, language, key, fallback)
}

// FishNames returns a copy for clients that render and search a whole roster.
func FishNames(language string) map[string]string {
	names := make(map[string]string, len(fishCatalog["zh"]))
	for key := range fishCatalog["zh"] {
		names[string(key)] = FishName(language, string(key), "")
	}
	return names
}

// FishKeyByName finds a fish_key from a localized or source name.
func FishKeyByName(name string) (string, bool) {
	return entityKeyByName(fishCatalog, name)
}

// ItemName returns a localized item name using its stable item_id.
// Unknown keys retain fallback, or the key itself when fallback is empty.
func ItemName(language, key, fallback string) string {
	if language == "pt" {
		if text := adminItemsPortuguese[key]; text != "" {
			return text
		}
	}
	return entityName(itemCatalog, language, key, fallback)
}

// ItemNames returns every known item_id mapped to a display name for language.
func ItemNames(language string) map[string]string {
	names := make(map[string]string, len(itemCatalog["zh"]))
	for key := range itemCatalog["zh"] {
		names[string(key)] = ItemName(language, string(key), "")
	}
	if language == "pt" {
		for id, name := range adminItemsPortuguese {
			if name != "" {
				names[id] = name
			}
		}
	}
	return names
}

// BaitNames returns source bait labels mapped to a display name.
// Portuguese is the only extra catalog; other languages keep the source label.
func BaitNames(language string) map[string]string {
	if language != "pt" {
		return map[string]string{}
	}
	out := make(map[string]string, len(baitPortuguese))
	for name, text := range baitPortuguese {
		out[name] = text
	}
	return out
}

func entityKeyByName(catalog Catalog, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	for _, language := range []string{"pt", "en", "ru", "zh"} {
		for key, text := range catalog[language] {
			if strings.EqualFold(strings.TrimSpace(text), name) {
				return string(key), true
			}
		}
	}
	return "", false
}

func entityName(catalog Catalog, language, key, fallback string) string {
	// Preserve database or administrator wording in the source language.
	if language == "zh" && fallback != "" {
		return fallback
	}
	if text, ok := catalog.Lookup(language, MessageID(key)); ok {
		return text
	}
	if fallback != "" {
		return fallback
	}
	return key
}
