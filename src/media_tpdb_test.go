package main

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The adult source joins the registry only when mature results are on and its own key is saved.
func TestAdultProviderOnlyWithSettingAndKey(t *testing.T) {
	keys := metaKeys{ThePornDB: "1234|abcdefghij"}
	has := func(ps []metaProvider) bool {
		for _, p := range ps {
			if p.Name() == "theporndb" {
				return true
			}
		}
		return false
	}
	if has(metaProviders(keys, false)) {
		t.Fatal("the adult source must not be in the registry while mature results are off")
	}
	if !has(metaProviders(keys, true)) {
		t.Fatal("the adult source must be in the registry while mature results are on and a key is saved")
	}
	if has(metaProviders(metaKeys{}, true)) {
		t.Fatal("the adult source must stay out without its own key")
	}
}

// With mature results off, nothing ever reaches the adult service.
func TestAdultProviderIsNeverAskedWhileOff(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	old := tpdbBase
	tpdbBase = srv.URL
	defer func() { tpdbBase = old }()

	keys := metaKeys{ThePornDB: "1234|abcdefghij"}
	metaSearch(context.Background(), metaProviders(keys, false), "", "some title", 2024, false)
	if n := atomic.LoadInt32(&hits); n != 0 {
		t.Fatalf("the adult service was asked %d times while the setting was off", n)
	}
	metaSearch(context.Background(), metaProviders(keys, true), "", "some title", 2024, true)
	if atomic.LoadInt32(&hits) == 0 {
		t.Fatal("the adult service must be asked once the setting is on")
	}
}

// The search answer becomes candidates that carry the title, the year and the artwork.
func TestAdultProviderSearch(t *testing.T) {
	var gotAuth, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[
			{"id":"uuid-1","title":"Example Scene One","date":"2021-11-15","rating":4.5,
			 "description":"<b>A description.</b>","poster_image":"https://cdn.example/p1.jpg",
			 "image":"https://cdn.example/i1.jpg","background":{"large":"https://cdn.example/b1.jpg"}},
			{"id":"","title":"no id"},
			{"id":"uuid-3","title":""}
		]}`))
	}))
	defer srv.Close()
	old := tpdbBase
	tpdbBase = srv.URL
	defer func() { tpdbBase = old }()

	p := tpdbProvider{key: "1234|abcdefghij"}
	cs, err := p.Search(context.Background(), "example scene one", 2021)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer 1234|abcdefghij" {
		t.Fatalf("the key must travel as a bearer token, got %q", gotAuth)
	}
	if !strings.Contains(gotQuery, "parse=") || !strings.Contains(gotQuery, "year=2021") {
		t.Fatalf("search query: %q", gotQuery)
	}
	if len(cs) != 1 {
		t.Fatalf("only the complete record is a candidate: %+v", cs)
	}
	c := cs[0]
	if c.Source != "theporndb" || c.ID != "uuid-1" || c.Kind != "movie" || !c.Adult {
		t.Fatalf("candidate: %+v", c)
	}
	if c.Title != "Example Scene One" || c.Year != "2021" || c.Poster != "https://cdn.example/p1.jpg" {
		t.Fatalf("candidate fields: %+v", c)
	}
}

// The full record fills plot, poster, background and rating, and marks the record adult.
func TestAdultProviderMeta(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/scenes/uuid-1" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"id":"uuid-1","title":"Example Scene One","date":"2021-11-15",
			"rating":4.25,"description":"<i>A description.</i>","poster_image":"https://cdn.example/p1.jpg",
			"background":{"large":"https://cdn.example/b1.jpg"}}}`))
	}))
	defer srv.Close()
	old := tpdbBase
	tpdbBase = srv.URL
	defer func() { tpdbBase = old }()

	p := tpdbProvider{key: "1234|abcdefghij"}
	m := &mediaMeta{Kind: "movie", Title: "Example Scene One"}
	if err := p.Meta(context.Background(), metaCandidate{Source: "theporndb", ID: "uuid-1"}, m); err != nil {
		t.Fatal(err)
	}
	if m.Plot != "A description." || m.Poster != "https://cdn.example/p1.jpg" || m.Background != "https://cdn.example/b1.jpg" {
		t.Fatalf("meta: %+v", m)
	}
	if m.Year != "2021" || !m.Adult {
		t.Fatalf("year and adult mark: %+v", m)
	}
	if len(m.Ratings) != 1 || m.Ratings[0].Source != "ThePornDB" || m.Ratings[0].Score != "4.2" {
		t.Fatalf("rating: %+v", m.Ratings)
	}
	// Enrich never touches a record that another provider matched.
	other := &mediaMeta{Kind: "movie", Title: "Something else"}
	if err := p.Enrich(context.Background(), other); err != nil || other.Plot != "" || len(other.Ratings) != 0 {
		t.Fatalf("enrich must leave the record alone: %+v %v", other, err)
	}
}

// A refused token is reported as invalid, an unreachable service as unreachable, and a good one as valid.
func TestAdultKeyCheck(t *testing.T) {
	cases := []struct {
		code int
		body string
		want string
	}{
		{200, `{"data":{"id":1,"name":"someone"}}`, keyValid},
		{401, `{"message":"Unauthenticated."}`, keyInvalid},
		{403, `{"message":"Unauthenticated."}`, keyInvalid},
		{403, `<html>blocked</html>`, keyUnreachable},
		{500, `oops`, keyUnreachable},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/auth/user" {
				t.Errorf("key check must use the account endpoint, got %s", r.URL.Path)
			}
			if r.Header.Get("Authorization") != "Bearer 1234|abcdefghij" {
				t.Errorf("key check must send the key as a bearer token")
			}
			w.WriteHeader(c.code)
			w.Write([]byte(c.body))
		}))
		old := tpdbBase
		tpdbBase = srv.URL
		if got := checkMetaKey(context.Background(), "theporndb", "1234|abcdefghij"); got != c.want {
			t.Errorf("code %d: got %q want %q", c.code, got, c.want)
		}
		tpdbBase = old
		srv.Close()
	}
}

// The adult service stores and reports its key like the others, and accepts the separator in a token.
func TestAdultKeyStoredAndShaped(t *testing.T) {
	dir := t.TempDir()
	k := metaKeys{}
	if !k.set("theporndb", "1234|abcdefghij") {
		t.Fatal("the service must be settable")
	}
	if err := saveMetaKeys(dir, k); err != nil {
		t.Fatal(err)
	}
	if back := loadMetaKeys(dir); back.ThePornDB != "1234|abcdefghij" || back.get("theporndb") == "" {
		t.Fatalf("round trip: %+v", back)
	}
	if !validMetaService("theporndb") {
		t.Fatal("the service must be known")
	}
	if !metaKeyOK("theporndb", "1234|abcdefghij") {
		t.Fatal("a token with a separator must be accepted")
	}
	if metaKeyOK("theporndb", "short") || metaKeyOK("theporndb", "has space in it") {
		t.Fatal("a key must still look like a key")
	}
	if metaKeyOK("tmdb", "1234|abcdefghij") {
		t.Fatal("the other services keep their own key shape")
	}
}

// Turning the setting on needs the owner's password; nothing else does.
func TestAdultPassGate(t *testing.T) {
	if adultPassOK("") || adultPassOK("   ") {
		t.Fatal("an empty password must never unlock")
	}
	for _, wrong := range []string{"wrong", "123456789012", "password", "000000000000"} {
		if adultPassOK(wrong) {
			t.Fatalf("%q must not unlock the setting", wrong)
		}
	}
	salt, e := hex.DecodeString(adultPassSaltHex)
	if e != nil || len(salt) < 16 {
		t.Fatalf("salt: %v %d", e, len(salt))
	}
	hash, e := hex.DecodeString(adultPassHashHex)
	if e != nil || len(hash) != 32 {
		t.Fatalf("hash: %v %d", e, len(hash))
	}
	if adultPassRounds < 100000 {
		t.Fatalf("too few rounds: %d", adultPassRounds)
	}
}

// The derivation matches the published PBKDF2-HMAC-SHA256 vectors.
func TestPBKDF2Vectors(t *testing.T) {
	cases := []struct {
		rounds int
		want   string
	}{
		{1, "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"},
		{2, "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43"},
	}
	for _, c := range cases {
		got := hex.EncodeToString(pbkdf2SHA256([]byte("password"), []byte("salt"), c.rounds, 32))
		if got != c.want {
			t.Errorf("%d rounds: got %s want %s", c.rounds, got, c.want)
		}
	}
}

// A record looked up while mature results were off is looked up again once the setting changes.
func TestAdultSettingInvalidatesOldLookups(t *testing.T) {
	dir := t.TempDir()
	metaCacheWrite(dir, "hash1", &metaCacheEntry{Query: "q", Meta: &mediaMeta{Kind: "movie"}, Adult: false})
	if e := metaCacheRead(dir, "hash1"); e == nil || e.Adult {
		t.Fatal("a record from an adult-off lookup is marked as such")
	}
	metaCacheWrite(dir, "hash2", &metaCacheEntry{Query: "q", Meta: &mediaMeta{Kind: "movie"}, Adult: true})
	if e := metaCacheRead(dir, "hash2"); e == nil || !e.Adult {
		t.Fatal("a record from an adult-on lookup is marked as such")
	}
}
