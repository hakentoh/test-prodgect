package i18n

import "testing"

func TestEntityNamesUseTheirCatalog(t *testing.T) {
	for _, entity := range []struct {
		name    string
		lookup  func(string, string, string) string
		catalog Catalog
		key     string
	}{
		{"fish", FishName, fishCatalog, "g_carp"},
		{"items", ItemName, itemCatalog, "worm_01"},
	} {
		t.Run(entity.name, func(t *testing.T) {
			for language, messages := range entity.catalog {
				t.Run(language, func(t *testing.T) {
					want := messages[MessageID(entity.key)]
					if want == "" {
						t.Fatalf("missing test entity: %s", entity.key)
					}
					if got := entity.lookup(language, entity.key, ""); got != want {
						t.Errorf("name = %q, want %q", got, want)
					}
				})
			}
		})
	}
}

func TestFishNamesPortuguese(t *testing.T) {
	names := FishNames("pt")
	if names["c.roach"] != "Pardelha Comum" {
		t.Fatalf("c.roach = %q", names["c.roach"])
	}
	if ItemNames("pt")["worm_01"] != "Minhoca" {
		t.Fatalf("worm_01 = %q", ItemNames("pt")["worm_01"])
	}
	if ItemNames("pt")["papermap_ladoga_01"] != "Mapa de Ladoga" {
		t.Fatalf("papermap_ladoga_01 = %q", ItemNames("pt")["papermap_ladoga_01"])
	}
	if ItemNames("pt")["aroma_aniseoil"] != "Óleo De Anis" {
		t.Fatalf("aroma_aniseoil = %q", ItemNames("pt")["aroma_aniseoil"])
	}
	if BaitNames("pt")["红蚯蚓"] != "Minhoca vermelha" {
		t.Fatalf("红蚯蚓 = %q", BaitNames("pt")["红蚯蚓"])
	}
	if BaitNames("pt")["椰子和奶油类"] != "Coco e creme" {
		t.Fatalf("椰子和奶油类 = %q", BaitNames("pt")["椰子和奶油类"])
	}
}

func TestCarpNamesByFishKey(t *testing.T) {
	for _, tc := range []struct{ language, carp, commonCarp string }{
		{"zh", "普通鲤鱼", "三花鲤鱼"},
		{"ru", "Карп чешуйчатый", "Сазан"},
		{"en", "Common Carp", "Wild Carp"},
	} {
		names := FishNames(tc.language)
		if got := names["carp"]; got != tc.carp {
			t.Errorf("%s carp = %q, want %q", tc.language, got, tc.carp)
		}
		if got := names["common_carp"]; got != tc.commonCarp {
			t.Errorf("%s common_carp = %q, want %q", tc.language, got, tc.commonCarp)
		}
	}
}

func TestHerringNamesByFishKey(t *testing.T) {
	for _, tc := range []struct{ language, chaHerring, cHerring string }{
		{"zh", "长体西鯡", "里海西鲱"},
		{"ru", "Сельдь черноморская", "Пузанок каспийский"},
		{"en", "Pontic shad", "Black-spined Herring"},
	} {
		names := FishNames(tc.language)
		if got := names["cha_herring"]; got != tc.chaHerring {
			t.Errorf("%s cha_herring = %q, want %q", tc.language, got, tc.chaHerring)
		}
		if got := names["c_herring"]; got != tc.cHerring {
			t.Errorf("%s c_herring = %q, want %q", tc.language, got, tc.cHerring)
		}
	}
}

func TestEntityNameFallbacks(t *testing.T) {
	catalog := Catalog{
		"zh":   {"known": "Base name", "missing-translation": "Base fallback"},
		"test": {"known": "Translated name"},
	}
	for _, tc := range []struct{ name, language, key, fallback, want string }{
		{"translation ignores source wording", "test", "known", "Changed source", "Translated name"},
		{"base preserves source wording", "zh", "known", "Custom source", "Custom source"},
		{"base without source", "zh", "known", "", "Base name"},
		{"missing translation", "test", "missing-translation", "Database name", "Base fallback"},
		{"unknown language", "unknown", "known", "Database name", "Base name"},
		{"unknown entity preserves source", "test", "custom-id", "Custom name", "Custom name"},
		{"unknown entity without source", "test", "custom-id", "", "custom-id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := entityName(catalog, tc.language, tc.key, tc.fallback); got != tc.want {
				t.Errorf("name = %q, want %q", got, tc.want)
			}
		})
	}
}
