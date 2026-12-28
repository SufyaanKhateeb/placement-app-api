package jobs

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func encodeReport(r report, format string) ([]byte, error) {
	rows := [][]string{
		{"Report", r.Name}, {"View", r.Kind}, {"Record", strconv.FormatInt(r.ID, 10)},
		{"Data through", r.Updated.UTC().Format(time.RFC3339)}, {"Time zone", "UTC"}, {"Metric version", "1"}, {"Coverage", r.Coverage},
		{"Section", "Measure", "Count", "Group size", "Unit"},
	}
	for _, group := range []struct {
		section string
		items   []reportRow
	}{{"Measures", r.Metrics}, {"Breakdown", r.Groups}} {
		for _, item := range group.items {
			n, total := "", ""
			if item.Value != nil {
				n = strconv.FormatInt(*item.Value, 10)
			}
			if item.Base != nil {
				total = strconv.FormatInt(*item.Base, 10)
			}
			rows = append(rows, []string{group.section, item.Label, n, total, item.Unit})
		}
	}
	if format == "xlsx" {
		return exportWorkbook(rows)
	}
	for _, row := range rows {
		for i, value := range row {
			trimmed := strings.TrimSpace(value)
			if strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") || strings.HasPrefix(value, "\n") ||
				trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
				row[i] = "'" + value
			}
		}
	}
	var output bytes.Buffer
	err := csv.NewWriter(&output).WriteAll(rows)
	return output.Bytes(), err
}

func exportWorkbook(rows [][]string) ([]byte, error) {
	var sheet bytes.Buffer
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for i, row := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, i+1)
		for j, value := range row {
			if i >= 8 && (j == 2 || j == 3) && value != "" {
				fmt.Fprintf(&sheet, `<c r="%c%d"><v>%s</v></c>`, 'A'+j, i+1, value)
				continue
			}
			fmt.Fprintf(&sheet, `<c r="%c%d" t="inlineStr"><is><t xml:space="preserve">`, 'A'+j, i+1)
			if err := xml.EscapeText(&sheet, []byte(value)); err != nil {
				return nil, err
			}
			sheet.WriteString("</t></is></c>")
		}
		sheet.WriteString("</row>")
	}
	sheet.WriteString("</sheetData></worksheet>")
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	files := []struct{ name, body string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Placement report" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`},
		{"xl/worksheets/sheet1.xml", sheet.String()},
	}
	for _, file := range files {
		dest, err := archive.Create(file.name)
		if err != nil {
			return nil, err
		}
		if _, err := dest.Write([]byte(file.body)); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
