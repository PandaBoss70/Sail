package main

import (
	"os"
	"strings"
	"testing"
)

// The four table rules the user asked for: every table's columns can be resized, put away and re-ordered,
// and each choice is remembered, while the Name column gets the most room the first time a table is drawn.
func TestEveryTableKeepsItsColumnLayout(t *testing.T) {
	js, err := os.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	for _, want := range []string{
		"sail.tableLayout.v1",            // the choices are kept, not just remembered for the session
		"function applyTableLayout(",     // one place that draws widths, order and hidden columns
		"function startColumnResize(",    // dragging a column's edge sets its width
		"function bindColumnReorder(",    // dragging a header moves the column
		"function openColumnMenu(",       // right-clicking a header shows and hides columns
		"tableLayoutSave()",              // every change is written back
		"layout.w[key] = width",          // the width that is kept is the one the pointer chose
		"layout.order = next",            // the order that is kept is the one the pointer chose
		"layout.hidden = layout.hidden.concat([key])", // hiding a column is kept too
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("app.js does not carry %q, so a table's columns are not the user's to arrange", want)
		}
	}
	// The name column is the one that gets the most room by default, and nothing else does.
	if !strings.Contains(src, "function defaultColumnWidth(key) { return isNameColumn(key) ? 320 : 130 }") {
		t.Fatal("the name column no longer gets the most room by default")
	}
	// The layout must be applied to every table, not only the ones that sort.
	if !strings.Contains(src, "querySelectorAll('table:not([data-sail-sort])')") {
		t.Fatal("tables that do not sort are left without a layout")
	}
}

// The download list keeps its own appearance settings, so the generic layer must stand aside for it.
func TestDownloadTableKeepsItsOwnAppearance(t *testing.T) {
	js, err := os.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), "table.dataset.sailLayout='off';") {
		t.Fatal("the generic column layout would fight the download list's own appearance settings")
	}
}

// A header click sorts by what the cell holds: names alphabetically, sizes and numbers by value, and a
// status column in the order a download moves through its states rather than alphabetically.
func TestHeaderClickSortsByTypeAndStatusOrder(t *testing.T) {
	js, err := os.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	if !strings.Contains(src, "const rank = statusRank(text.toLowerCase());") {
		t.Fatal("a status column is still sorted alphabetically")
	}
	// The rank comes from the labels the app itself shows, in the order a download moves through them.
	start := strings.Index(src, "const order = [")
	if start < 0 {
		t.Fatal("the status order is gone")
	}
	line := src[start : strings.Index(src[start:], "]")+start]
	for _, pair := range [][2]string{{"'queued'", "'downloading'"}, {"'downloading'", "'complete'"}, {"'complete'", "'error'"}} {
		if strings.Index(line, pair[0]) > strings.Index(line, pair[1]) {
			t.Fatalf("%s should sort before %s", pair[0], pair[1])
		}
	}
	// The second click reverses, and the sort is applied by value, not by reversing the drawn order.
	if !strings.Contains(src, "else if (current.dir === 'asc') tableSorts.set(key, { index, dir: 'desc' });") {
		t.Fatal("the second click on a header no longer reverses the sort")
	}
}

// The row that spans a table stays inside it: the text wraps and nothing pushes the table past its box.
func TestSpanningRowStaysInsideItsTable(t *testing.T) {
	js, err := os.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(js), "className='download-detail-cell'"); n != 2 {
		t.Fatalf("the spanning rows are marked %d times, want 2 (the detail row and the virus-check row)", n)
	}
	css, err := os.ReadFile("theme.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".download-detail-cell{white-space:normal;overflow-wrap:anywhere", ".download-table-wrap{overflow-x:auto", ".col-grip{", ".table-cols-menu{"} {
		if !strings.Contains(string(css), want) {
			t.Fatalf("theme.css is missing %q", want)
		}
	}
}
