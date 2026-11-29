package main

import "testing"

func TestListAppearanceValidationAtomicAndToken(t *testing.T) {
	a := testApp(t)
	p := defaultListAppearance()
	oldToken := a.settingsTokens()["list-appearance"]
	p.FontSize = 17
	p.Columns[0], p.Columns[2] = p.Columns[2], p.Columns[0]
	p.Columns[1].Visible = false
	p.Columns[0].Width = 300
	if e := a.saveListAppearance(p); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil || b.listAppearance().FontSize != 17 || b.listAppearance().Columns[0].Key != "Status" {
		t.Fatal(e)
	}
	w := repairRequest(t, a, "list-appearance", map[string]interface{}{"ExpectedSettingsToken": oldToken, "ListAppearance": defaultListAppearance()})
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
	for _, mutate := range []func(*DownloadListAppearance){func(p *DownloadListAppearance) { p.FontSize = 9 }, func(p *DownloadListAppearance) { p.Columns[0].Width = 601 }, func(p *DownloadListAppearance) { p.Columns[0].Key = p.Columns[1].Key }, func(p *DownloadListAppearance) { p.Columns = p.Columns[:2] }} {
		bad := defaultListAppearance()
		mutate(&bad)
		if e = a.saveListAppearance(bad); e == nil || a.listAppearance().FontSize != 17 {
			t.Fatal("invalid leaked", e)
		}
	}
}

func TestListFontFamilyValidationAndLegacy(t *testing.T) {
	a := testApp(t)
	p := defaultListAppearance()
	for _, family := range []string{"", "system", "serif", "monospace"} {
		p.FontFamily = family
		if e := a.saveListAppearance(p); e != nil {
			t.Fatal(e)
		}
		b, e := newApp(a.dir)
		if e != nil || b.listAppearance().FontFamily != family {
			t.Fatal(e)
		}
	}
	p.FontFamily = "untrusted; color:red"
	if e := a.saveListAppearance(p); e == nil || a.listAppearance().FontFamily != "monospace" {
		t.Fatal("invalid family leaked")
	}
}
