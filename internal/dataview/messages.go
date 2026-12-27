package dataview

import "browser/internal/i18n"

func title() string     { return i18n.T("dataview.title", "Data viewer") }
func tree() string      { return i18n.T("dataview.tree", "Tree") }
func raw() string       { return i18n.T("dataview.raw", "Raw") }
func pretty() string    { return i18n.T("dataview.pretty", "Indented") }
func headers() string   { return i18n.T("dataview.headers", "Headers") }
func save() string      { return i18n.T("dataview.save", "Save") }
func filter() string    { return i18n.T("dataview.filter", "Filter") }
func expand() string    { return i18n.T("dataview.expand", "Expand all") }
func collapse() string  { return i18n.T("dataview.collapse", "Collapse all") }
func depth() string     { return i18n.T("dataview.depth", "Expand to depth") }
func copyValue() string { return i18n.T("dataview.copy_value", "Copy value") }
func copyPath() string  { return i18n.T("dataview.copy_path", "Copy path") }
func limit() string     { return i18n.T("dataview.limit", "Preview limit reached. Showing source.") }
func parseError(n int) string {
	return i18n.T("dataview.parse_error", "Parse error at byte {n}", "n", n)
}
func xssi() string       { return i18n.T("dataview.xssi", "XSSI prefix detected") }
func previous() string   { return i18n.T("dataview.previous", "Previous") }
func next() string       { return i18n.T("dataview.next", "Next") }
func duplicate() string  { return i18n.T("dataview.duplicate", "Duplicate key") }
func tableName() string  { return i18n.T("dataview.table_name", "Table") }
func headerRow() string  { return i18n.T("dataview.header_row", "Toggle header row") }
func sortText() string   { return i18n.T("dataview.sort_text", "Sort as text") }
func sortNumber() string { return i18n.T("dataview.sort_number", "Sort as numbers") }
func ragged() string     { return i18n.T("dataview.ragged", "Uneven row") }
