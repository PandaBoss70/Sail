package main

import (
	"context"
	"strings"
	"testing"
)

// The names below are real ones from the site the user tests with, plus a plain name and a short adult
// name. They are the test set for the scene lookup: what it splits, what it asks, and which answer it
// keeps.
var sceneNames = []string{
	"FillUpMyMom.26.10.20.Syren.De.Mer.XXX.720p.MP4-XXX[XC]",
	"FilthyTaboo.26.11.27.Syren.De.Mer.And.Dee.Williams.XXX.720p.MP4-XXX[XC]",
	"MyFriendsHotMom.26.10.03.Syren.De.Mer.XXX.480p.MP4-XXX[XC]",
	"1111Customs.24.07.08.Millie.Morgon.Syren.De.Mer.Intense.Ass.Eating.Pillow.Princess.XXX.720p.MP4-VSE",
	"[NaughtyAmerica] Hot and horny Milf Syren De Mer wants her daughter's boyfriend's big cock XXX (1080p)",
	"Syren.De.Mer.XXX.1080p",
	"PlainName",
}

// The lookup asks with the item's own words, never with the cast alone, and the words it asks with carry
// no technical token.
func TestSceneQueryIsTheItemNameNotTheCast(t *testing.T) {
	technical := []string{"720p", "480p", "1080p", "2160p", "mp4", "vse", "xxx", "xc"}
	for _, name := range sceneNames {
		rel := parseReleaseName(name)
		qs := sceneQueries(rel, name)
		if len(qs) == 0 {
			t.Fatalf("%q: no query", name)
		}
		cast := strings.Join(strings.Fields(rel.Rest), " ")
		for _, q := range qs {
			if cast != "" && strings.EqualFold(strings.TrimSpace(q), cast) && rel.Site != "" {
				t.Errorf("%q: asks %q, which is the cast alone", name, q)
			}
			for _, tok := range technical {
				for _, w := range strings.Fields(strings.ToLower(q)) {
					if w == tok {
						t.Errorf("%q: asks %q, which still carries %q", name, q, tok)
					}
				}
			}
		}
		t.Logf("%-72s site=%-16q date=%-9q rest=%q\n    asks: %v", name, rel.Site, rel.Date, rel.Rest, qs)
	}
}

// A scene released on another day is not this video, whatever order the source lists it in, and the
// right scene is kept even when the source puts it second.
func TestScenePickRejectsAnotherDayAndIgnoresOrder(t *testing.T) {
	rel := parseReleaseName("FillUpMyMom.26.10.20.Syren.De.Mer.XXX.720p.MP4-XXX[XC]")
	other := metaCandidate{Source: "theporndb", ID: "1", Title: "Syren De Mer", Year: "2025", Date: "2025-05-01", Adult: true}
	right := metaCandidate{Source: "theporndb", ID: "2", Title: "FillUpMyMom 26 10 20 Syren De Mer XXX 720p MP4-XXX", Year: "2026", Date: "2026-10-20", Adult: true}
	picked, ok := scenePick(rel, []metaCandidate{other, right})
	if !ok || len(picked) != 1 || picked[0].ID != "2" {
		t.Fatalf("picked %v (ok=%v), want the scene released on the name's own day", picked, ok)
	}
	if picked, ok := scenePick(rel, []metaCandidate{other}); ok {
		t.Fatalf("kept %v, which is another day's scene", picked)
	}
}

// A name with no release date keeps a candidate only when it shares the site and the name's words.
func TestScenePickWithoutDate(t *testing.T) {
	rel := parseReleaseName("[NaughtyAmerica] Hot and horny Milf Syren De Mer wants her daughter's boyfriend's big cock XXX (1080p)")
	if rel.Adult == false {
		t.Fatal("not read as an adult name")
	}
	stranger := metaCandidate{Source: "theporndb", ID: "1", Title: "Syren De Mer", Adult: true}
	if picked, ok := scenePick(rel, []metaCandidate{stranger}); ok {
		t.Fatalf("kept %v for a name it shares no words with", picked)
	}
	right := metaCandidate{Source: "theporndb", ID: "2", Title: "NaughtyAmerica Hot and horny Milf Syren De Mer wants her daughter's boyfriend's big cock", Adult: true}
	if picked, ok := scenePick(rel, []metaCandidate{stranger, right}); !ok || picked[0].ID != "2" {
		t.Fatalf("picked %v (ok=%v)", picked, ok)
	}
}

// sceneFake is a stand-in for the adult source: it records every query it is asked and answers each one
// with the candidate list the test gave it.
type sceneFake struct {
	asked  []string
	answer map[string][]metaCandidate
}

func (f *sceneFake) Name() string   { return "theporndb" }
func (f *sceneFake) NeedsKey() bool { return true }
func (f *sceneFake) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	f.asked = append(f.asked, title)
	return f.answer[title], nil
}
func (f *sceneFake) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error { return nil }
func (f *sceneFake) Enrich(ctx context.Context, m *mediaMeta) error                { return nil }

// The whole resolution path: the item's own name is asked first, a performer entry that comes back first
// is thrown away, and the query that resolved it is the one the picker starts from.
func TestSceneLookupResolvesTheItemNotThePerformer(t *testing.T) {
	name := "FillUpMyMom.26.10.20.Syren.De.Mer.XXX.720p.MP4-XXX[XC]"
	rel := parseReleaseName(name)
	fake := &sceneFake{answer: map[string][]metaCandidate{
		"FillUpMyMom 26.10.20 Syren De Mer": {
			{Source: "theporndb", ID: "performer", Title: "Syren De Mer", Year: "2025", Date: "2025-05-01", Adult: true},
			{Source: "theporndb", ID: "scene", Title: "FillUpMyMom 26 10 20 Syren De Mer XXX 720p MP4-XXX", Year: "2026", Date: "2026-10-20", Adult: true},
		},
	}}
	old := sceneSource
	sceneSource = func(string) metaProvider { return fake }
	defer func() { sceneSource = old }()

	cands, answered, _, _, used := metaFindScene(context.Background(), metaKeys{ThePornDB: "k"}, rel, name)
	if answered == 0 || len(cands) == 0 {
		t.Fatalf("nothing resolved (answered=%d, cands=%v, asked=%v)", answered, cands, fake.asked)
	}
	if cands[0].ID != "scene" {
		t.Fatalf("resolved %q instead of the item", cands[0].Title)
	}
	if used != "FillUpMyMom 26.10.20 Syren De Mer" {
		t.Fatalf("asked with %q first", used)
	}
	if len(fake.asked) == 0 || fake.asked[0] != "FillUpMyMom 26.10.20 Syren De Mer" {
		t.Fatalf("first question was %v", fake.asked)
	}
}

// The card title is the item's own title: a record titled only by its cast is replaced, and a record that
// already names the film keeps its own title.
func TestAdultCardTitle(t *testing.T) {
	rel := parseReleaseName("FillUpMyMom.26.10.20.Syren.De.Mer.XXX.720p.MP4-XXX[XC]")
	if got := adultCardTitle(rel, "Syren De Mer"); got != "FillUpMyMom 26.10.20 Syren De Mer" {
		t.Errorf("cast-only record: title %q", got)
	}
	if got := adultCardTitle(rel, "FillUpMyMom 26 10 20 Syren De Mer"); got != "FillUpMyMom 26 10 20 Syren De Mer" {
		t.Errorf("record naming the film: title %q", got)
	}
	plain := parseReleaseName("1111Customs.24.07.08.Millie.Morgon.Syren.De.Mer.Intense.Ass.Eating.Pillow.Princess.XXX.720p.MP4-VSE")
	if got := adultCardTitle(plain, "Intense Ass Eating Pillow Princess"); got != "Intense Ass Eating Pillow Princess" {
		t.Errorf("film after the cast: title %q", got)
	}
	if got := adultCardTitle(plain, "Syren De Mer"); got != plain.AdultName() {
		t.Errorf("cast-only record for the long name: title %q", got)
	}
}

// A movie or a series is untouched by any of this.
func TestOrdinaryNamesAreNotSceneLookups(t *testing.T) {
	for _, name := range []string{"Reacher.S04E04.720p.x264-FENIX", "xXx.2002.1080p.BluRay.x264-SPARKS", "PlainName"} {
		rel := parseReleaseName(name)
		if sceneLookupApplies(rel) {
			t.Errorf("%q would be routed to the adult source (site=%q, date=%q)", name, rel.Site, rel.Date)
		}
	}
}
