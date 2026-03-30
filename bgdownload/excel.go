package bgdownload

import (
	"fmt"

	"github.com/xuri/excelize/v2"
)

// writeExcel creates an Excel file at filePath with a single sheet named sheetName.
// headers becomes the first row; each element of rows becomes a subsequent row.
// Cell values are passed as-is to excelize, which preserves native Go types
// (int, float64, string, bool, time.Time, etc.) as proper Excel cell types.
func writeExcel(filePath, sheetName string, headers []string, rows [][]any) error {
	f := excelize.NewFile()
	defer f.Close() //nolint:errcheck

	// Rename the default sheet.
	defaultSheet := f.GetSheetName(0)
	if err := f.SetSheetName(defaultSheet, sheetName); err != nil {
		return fmt.Errorf("rename sheet: %w", err)
	}

	// Apply a simple bold style to the header row.
	boldStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true},
	})
	if err != nil {
		return fmt.Errorf("create header style: %w", err)
	}

	// Write headers (row 1).
	for col, h := range headers {
		cell, err := excelize.CoordinatesToCellName(col+1, 1)
		if err != nil {
			return fmt.Errorf("header cell name col=%d: %w", col, err)
		}
		if err := f.SetCellValue(sheetName, cell, h); err != nil {
			return fmt.Errorf("set header %q: %w", h, err)
		}
		if err := f.SetCellStyle(sheetName, cell, cell, boldStyle); err != nil {
			return fmt.Errorf("style header %q: %w", h, err)
		}
	}

	// Write data rows (starting at row 2).
	for rowIdx, row := range rows {
		excelRow := rowIdx + 2 // 1-indexed, skip header row
		for colIdx, val := range row {
			cell, err := excelize.CoordinatesToCellName(colIdx+1, excelRow)
			if err != nil {
				return fmt.Errorf("data cell name row=%d col=%d: %w", rowIdx, colIdx, err)
			}
			if err := f.SetCellValue(sheetName, cell, val); err != nil {
				return fmt.Errorf("set cell (%d,%d): %w", rowIdx, colIdx, err)
			}
		}
	}

	if err := f.SaveAs(filePath); err != nil {
		return fmt.Errorf("save excel file: %w", err)
	}
	return nil
}
