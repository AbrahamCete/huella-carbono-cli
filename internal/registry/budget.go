package registry

import "reflect"

// maxRetainedBytes limits the text that one result keeps. Rows refer to shared strings, so
// a workbook of a few kilobytes could otherwise expand to gigabytes when it is encoded.
// The largest page of the footprint workbook of December 2026 needs about 0.25 MiB.
const maxRetainedBytes = 8 << 20

// textBudget counts the text that a result keeps. Its zero value is an unused budget.
type textBudget struct{ used int }

func (b *textBudget) keep(bytes int) error {
	if b.used += bytes; b.used > maxRetainedBytes {
		return formatErrorf("the selected rows contain more than %d MiB of text", maxRetainedBytes>>20)
	}
	return nil
}

// textBytes adds up the string and *string fields of a row, so that new fields count
// without further changes.
func textBytes(row any) int {
	n := 0
	v := reflect.ValueOf(row)
	for i := range v.NumField() {
		f := v.Field(i)
		if f.Kind() == reflect.Pointer {
			f = f.Elem() // the zero Value for nil
		}
		if f.Kind() == reflect.String {
			n += f.Len()
		}
	}
	return n
}
