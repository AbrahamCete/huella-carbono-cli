package registry

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/AbrahamCete/huella-carbono-cli/internal/registrytest"
)

func TestSerialDate(t *testing.T) {
	for _, tt := range []struct {
		serial float64
		d1904  bool
		want   string
	}{
		{1, false, "1900-01-01"},
		{59, false, "1900-02-28"},
		{60, false, "<nil>"}, // the leap day that Excel invented
		{61, false, "1900-03-01"},
		{41850, false, "2014-07-30"},
		{46374, false, "2026-12-18"},
		{46374.99, false, "2026-12-18"},
		{0, false, "<nil>"},
		{-5, false, "<nil>"},
		{1e300, false, "<nil>"},
		{2958465, false, "9999-12-31"},
		{0, true, "1904-01-01"},
		{44912, true, "2026-12-18"},
	} {
		if got := text(serialDate(tt.serial, tt.d1904)); got != tt.want {
			t.Errorf("serial %v (1904: %t) = %s, want %s", tt.serial, tt.d1904, got, tt.want)
		}
	}
}

func TestParseNumber(t *testing.T) {
	for _, tt := range []struct {
		in   cell
		want float64
		ok   bool
	}{
		{cell{cellNumber, "71.680000000000007"}, 71.68, true},
		{cell{cellNumber, "2.9899999999999999E-2"}, 0.0299, true},
		{cell{cellText, "12.045.591"}, 12045591, true},
		{cell{cellText, "1.234,5"}, 1234.5, true},
		{cell{cellText, "7"}, 7, true},
		{cell{cellText, "1.5"}, 0, false},
		{cell{cellText, "-"}, 0, false},
		{cell{cellText, "\u2002"}, 0, false},
		{cell{cellNumber, "NaN"}, 0, false},
		{cell{cellNumber, "1e999"}, 0, false},
		{cell{cellOther, "#NUM!"}, 0, false},
		{cell{}, 0, false},
	} {
		if got, ok := parseNumber(tt.in); got != tt.want || ok != tt.ok {
			t.Errorf("%+v = %v, %v", tt.in, got, ok)
		}
	}
}

func TestColumnIndex(t *testing.T) {
	for ref, want := range map[string]int{"A1": 0, "Z9": 25, "AA10": 26, "AB12": 27, "IV1": 255, "IW1": -1, "ZZZZZZZZZZZZZZ1": -1, "A": -1, "1": -1, "a1": -1, "A1B": -1, "": -1} {
		if got := columnIndex(ref); got != want {
			t.Errorf("%s = %d, want %d", ref, got, want)
		}
	}
}

func TestSheetsResolveByNameAndCellsAreSparse(t *testing.T) {
	body := registrytest.Workbook(
		registrytest.Sheet{Name: "Otra", Rows: [][]any{{"wrong"}}},
		registrytest.Sheet{Name: "PROYECTOS EN REVISIÓN ", Rows: [][]any{
			append(make([]any, 27), "AB1", registrytest.Inline("inline"), registrytest.RawCell{Type: "e", XML: "<v>#NUM!</v>"}, registrytest.RawCell{Type: "str", XML: "<f>A1</f><v>formula</v>"}, 5),
		}},
	)
	wb, err := openWorkbook(body)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := wb.sharedStrings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = wb.rows(context.Background(), "Proyectos en revisión", shared, func(cells []cell) error {
		calls++
		want := []cell{{cellText, "AB1"}, {cellText, "inline"}, {cellOther, "#NUM!"}, {cellText, "formula"}, {cellNumber, "5"}}
		if len(cells) != 32 || fmt.Sprint(cells[27:]) != fmt.Sprint(want) || cells[0].kind != cellEmpty {
			t.Errorf("cells = %+v", cells)
		}
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("rows = %d, %v", calls, err)
	}
}

func TestCellsWithoutReferencesFollowEachOther(t *testing.T) {
	wb, err := openWorkbook(registrytest.Workbook(registrytest.Sheet{Name: "S", Raw: `<x:worksheet xmlns:x="m"><x:sheetData><x:row><x:c><x:v>1</x:v></x:c><x:c r="C1"/><x:c><x:v>4</x:v></x:c></x:row><x:row/></x:sheetData></x:worksheet>`}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := wb.rows(context.Background(), "S", nil, func(cells []cell) error { got = append(got, fmt.Sprint(cells)); return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ";") != "[{2 1} {0 } {0 } {2 4}];[]" {
		t.Errorf("rows = %v", got)
	}
}

// replacePart changes the body of one ZIP entry.
func replacePart(parts []registrytest.Part, name string, change func(string) string) []registrytest.Part {
	out := append([]registrytest.Part(nil), parts...)
	for i := range out {
		if out[i].Name == name {
			out[i].Body = change(out[i].Body)
		}
	}
	return out
}

func TestHostileWorkbooksAreRefused(t *testing.T) {
	const sheet = "xl/worksheets/sheet1.xml"
	parts := registrytest.Parts(registrytest.FootprintSheet(registrytest.FootprintRows()...))
	with := func(name string, change func(string) string) []byte {
		return registrytest.Zip(replacePart(parts, name, change))
	}
	set := func(body string) func(string) string { return func(string) string { return body } }
	good := registrytest.Zip(parts)
	flood := parts
	for i := range maxZipEntries {
		flood = append(flood[:len(flood):len(flood)], registrytest.Part{Name: fmt.Sprint("x", i)})
	}
	badCRC := bytes.Clone(good)
	central := bytes.Index(badCRC, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(badCRC[central+16:], 1)
	lyingSize := bytes.Clone(good)
	binary.LittleEndian.PutUint32(lyingSize[central+24:], 10)

	for name, body := range map[string][]byte{
		"empty":                 {},
		"html":                  []byte("<html>blocked</html>"),
		"truncated":             good[:len(good)/2],
		"bad checksum":          badCRC,
		"false size":            lyingSize,
		"too many entries":      registrytest.Zip(flood),
		"duplicate entries":     registrytest.Zip(append(parts[:len(parts):len(parts)], parts[0])),
		"no workbook":           registrytest.Zip(parts[:1]),
		"sheet bomb":            with(sheet, set(strings.Repeat(" ", maxSheetBytes+1))),
		"string bomb":           with("xl/sharedStrings.xml", set(strings.Repeat(" ", maxSharedStringBytes+1))),
		"doctype":               with(sheet, func(s string) string { return `<!DOCTYPE a [<!ENTITY b "c">]>` + s }),
		"truncated XML":         with(sheet, func(s string) string { return s[:len(s)/2] }),
		"malformed XML":         with(sheet, set("<worksheet><a b></worksheet>")),
		"deep XML":              with(sheet, set(strings.Repeat("<a>", maxXMLDepth+1))),
		"bad string index":      with(sheet, set(`<worksheet><sheetData><row><c t="s"><v>99999</v></c></row></sheetData></worksheet>`)),
		"bad reference":         with(sheet, set(`<worksheet><sheetData><row><c r="ZZZ1"><v>1</v></c></row></sheetData></worksheet>`)),
		"long cell":             with(sheet, set(`<worksheet><sheetData><row><c t="str"><v>`+strings.Repeat("a", maxCellBytes+1)+`</v></c></row></sheetData></worksheet>`)),
		"no header":             with(sheet, set(`<worksheet><sheetData/></worksheet>`)),
		"external target":       with("xl/_rels/workbook.xml.rels", func(s string) string { return strings.ReplaceAll(s, " Target=", ` TargetMode="External" Target=`) }),
		"target outside of zip": with("xl/_rels/workbook.xml.rels", func(s string) string { return strings.ReplaceAll(s, "worksheets/", "../../etc/") }),
		"missing sheet":         registrytest.Workbook(registrytest.Sheet{Name: "LISTADO"}),
	} {
		t.Run(name, func(t *testing.T) {
			c, srv := newTestClient(t)
			srv.SetBody(registrytest.FootprintsPath, body)
			var up *UpstreamError
			if err := fetchErr(c); !errors.As(err, &up) || srv.Hits.Load() != 1 {
				t.Errorf("err = %v after %d requests", err, srv.Hits.Load())
			}
		})
	}
}

func TestHeaderChanges(t *testing.T) {
	change := func(from string, to any) []byte {
		sheet := registrytest.FootprintSheet(registrytest.FootprintRows()...)
		header := append([]any(nil), registrytest.FootprintHeader...)
		for i, h := range header {
			if h == from {
				header[i] = to
			}
		}
		sheet.Rows[0] = header
		return registrytest.Workbook(sheet)
	}
	for _, tt := range []struct {
		name, from string
		to         any
		want       string // error text, or "" for success
		warning    string
	}{
		{"cosmetic", "NOMBRE ORGANIZACIÓN", " Nombre\nOrganización ", "", ""},
		{"optional column gone", "REDUCCIÓN", nil, "", "missing_columns"},
		{"required column gone", "NIF", nil, "lacks the columns: nif", ""},
		{"other unit", "HUELLA TOTAL \n(tCO2 - tCO2e)", "HUELLA TOTAL (kg)", "another unit", ""},
		{"duplicate", "SECTOR", "NIF", "duplicated", ""},
		{"identifier gone", "CÓDIGO", "X", "no recognizable header", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, srv := newTestClient(t)
			srv.SetBody(registrytest.FootprintsPath, change(tt.from, tt.to))
			res, err := c.Footprints(context.Background(), FootprintsQuery{Limit: 1})
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || res.TotalMatched != 7 || codes(res.Warnings)["missing_columns"] != (tt.warning != "") {
				t.Fatalf("result = %+v, %v", res, err)
			}
		})
	}
}
