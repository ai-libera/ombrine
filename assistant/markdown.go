package assistant

import "browser/internal/markdown"

// Keep the panel's HTTP-only link policy and short language labels.
type MDKind = markdown.MDKind
type MDSpan = markdown.MDSpan
type MDBlock = markdown.MDBlock

const (
	MDPara      = markdown.MDPara
	MDHeading   = markdown.MDHeading
	MDBullet    = markdown.MDBullet
	MDNumbered  = markdown.MDNumbered
	MDQuote     = markdown.MDQuote
	MDCode      = markdown.MDCode
	MDRule      = markdown.MDRule
	mdMaxBlocks = markdown.MaxBlocks
)

func ParseMarkdown(s string) []MDBlock {
	return (markdown.Parser{Language: oneLineCut}).ParseMarkdown(s)
}

func ParseInline(s string) []MDSpan {
	return (markdown.Parser{}).ParseInline(s)
}
