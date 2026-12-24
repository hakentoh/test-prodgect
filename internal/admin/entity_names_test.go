package admin

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"
)

func TestAdminEntityResources(t *testing.T) {
	db, err := sql.Open("sqlite", "file:../../server_data/static.sqlite3?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT DISTINCT d.item_id, c.name_zh FROM item_def d
		JOIN item_catalog c USING(item_id) WHERE d.category IN (27,58)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var baits map[string]baitTranslation
	if err := json.Unmarshal(baitNamesJSON, &baits); err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		bait, ok := baits[id]
		if !ok && strings.IndexFunc(name, func(r rune) bool { return unicode.Is(unicode.Han, r) }) < 0 {
			continue // Zig foam names are already in English.
		}
		if bait.Zh != name || bait.En == "" || bait.Ru == "" {
			t.Errorf("%s (%s): missing or stale translation %+v", id, name, bait)
		}
		delete(baits, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(baits) != 0 {
		t.Fatalf("%d unknown bait IDs", len(baits))
	}
	for lang, names := range translatedNames {
		for term, label := range names.Terms {
			if label == "" {
				t.Errorf("%s: ambiguous rule %q needs a neutral translation", lang, term)
			}
		}
	}
}

func TestAdminEntityPage(t *testing.T) {
	raw := readIndexHTML(t)
	for lang, want := range map[string]string{"en": "Grass Carp", "ru": "Амур белый", "fr": "Grass Carp", "ja": "Grass Carp", "pt": "Carpa-capim", "zh": ""} {
		page := string(renderIndex(raw, lang))
		_, tail, _ := strings.Cut(page, "window.__ENTITY_NAMES__=")
		var names entityNames
		if err := json.NewDecoder(strings.NewReader(tail)).Decode(&names); err != nil {
			t.Fatal(err)
		}
		if names.Fish["g_carp"] != want {
			t.Errorf("%s: wrong fish name %q", lang, names.Fish["g_carp"])
		}
		if lang == "zh" && (len(names.Items) != 0 || len(names.Terms) != 0) {
			t.Error("zh must preserve source names")
		}
	}
	en := namesForLanguage("en")
	if en.Items["boils_hvz_sc10"] != "Sweet corn 10" || en.Items["plt_op_stc10"] != "Sweet Corn Pellets 10" || en.Terms["甜玉米 10"] != "Sweet corn 10" {
		t.Error("same-name items must remain distinct, ambiguous rules use neutral wording")
	}
	if en.Terms["甜玉米 Pop-Ups 15"] != "Sweet corn Pop-up 15" || en.Terms["毛翅目幼虫"] != "Caddisfly larva" {
		t.Error("rule aliases and non-breaking spaces must not prevent display lookup")
	}
	if en.Items["boils_hvz_sc_pu15"] != "Sweet corn Pop-up 15" || en.Items["dip_mm_hd"] != "Hot Devil" || en.Terms["蚯蚓"] != "Worm" {
		t.Error("missing size, dip or bait term")
	}
	pt := namesForLanguage("pt")
	for term, label := range pt.Terms {
		if strings.IndexFunc(label, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
			t.Errorf("pt: rule %q still contains Chinese: %q", term, label)
		}
	}
	if pt.Terms["旋转饵系列"] != "Spinner series" || pt.Terms["普遍旋转饵3号 系列"] != "Standard spinner #3 series" {
		t.Errorf("pt: Chinese series stems must fall back to English: %q / %q", pt.Terms["旋转饵系列"], pt.Terms["普遍旋转饵3号 系列"])
	}
	if pt.Terms["Hornet系列"] != "Série Hornet" {
		t.Errorf("pt: ASCII series term = %q, want Série Hornet", pt.Terms["Hornet系列"])
	}
}

func TestAdminEntitySearch(t *testing.T) {
	db := testDB(t)
	_, err := db.SQL.Exec(`
		INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh,in_map_roster,in_habitat) VALUES('lake','g_carp','草鱼',1,1);
		INSERT INTO loc_fish(loc,fish_key,name_zh,catches) VALUES('lake','g_carp','草鱼',10);
		INSERT INTO species_weight(fish_key,min_g,max_g) VALUES('g_carp',20,1000);
		INSERT INTO item_def(numeric_id,item_id,category,kind,brand,attrs_json) VALUES
			(901,'worm_01',27,'bait','','{"fopbhlmkcpe":6}'), (902,'aaa',27,'bait','','{}');
		INSERT INTO item_catalog(item_id,name_zh,kind) VALUES('worm_01','蚯蚓','bait'),('aaa','AAA','bait');
		INSERT INTO shop_item(store_id,item_id,silver,gold,stock) VALUES('test','worm_01',100,0,20);`)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db}
	for _, tc := range []struct {
		handler              http.HandlerFunc
		query, want, exclude string
	}{
		{s.handleBaitPrefs, "q=АМУР&loc=lake", "草鱼", "Амур"},
		{s.handleBaitPrefs, "q=АМУР&loc=other", "", "草鱼"},
		{s.handleFishPool, "q=белый", "草鱼", "Амур"},
		{s.handleBaitItems, "q=ЧЕРВЬ&sub=6", "蚯蚓", "Червь"},
		{s.handleBaitItems, "q=червь&cat=17", "", "蚯蚓"},
		{s.handleBaitItems, "q=worm_01", "蚯蚓", "Червь"},
		{s.handleBaitItems, "q=蚯蚓", "worm_01", "Червь"},
		{s.handleCatalogItems, "q=Червь", "蚯蚓", "Червь"},
		{s.handleStoreItems, "q=Червь&store_id=test", "worm_01", "Червь"},
	} {
		req := httptest.NewRequest("GET", "/?limit=1&"+tc.query, nil)
		req.AddCookie(&http.Cookie{Name: "lang", Value: "ru"})
		w := httptest.NewRecorder()
		tc.handler(w, req)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, tc.want) || strings.Contains(body, tc.exclude) {
			t.Errorf("%s: %d %s", tc.query, w.Code, body)
		}
	}
}
