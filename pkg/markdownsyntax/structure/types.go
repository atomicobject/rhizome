package structure

import "strings"

import "github.com/atomicobject/rhizome/pkg/markdownsyntax"

type Shape string

const (
	Section      Shape = "SECTION"
	ListItem     Shape = "LIST_ITEM"
	CheckboxItem Shape = "CHECKBOX_ITEM"
)

type ByteRange struct{ Start, End int }

func (r ByteRange) Len() int {
	if r.End <= r.Start {
		return 0
	}
	return r.End - r.Start
}
func (r ByteRange) Valid(n int) bool { return r.Start >= 0 && r.End >= r.Start && r.End <= n }

// shift keeps an empty range at zero, which stands for no range.
func (r ByteRange) shift(n int) ByteRange {
	if r.Len() == 0 {
		return ByteRange{}
	}
	return ByteRange{Start: r.Start + n, End: r.End + n}
}

type InlineFieldSpan struct {
	Key, Value                                  string
	LineRange, KeyRange, ValueRange, WholeRange ByteRange
	PropertyKey, AuthoringStyle                 string
	// Brackets is the closest pair around the key, empty when there is none. WholeRange
	// includes it when it holds nothing but this field.
	Brackets ByteRange
}

// ItemTextEnd is where an item's text ends when one of its fields follows: before the
// field and before the brackets it stands in, unless the item opens with other text in them.
func ItemTextEnd(content string, itemStart int, whole, brackets ByteRange) int {
	if brackets.Len() == 0 || whole.Start <= brackets.Start {
		return whole.Start
	}
	if brackets.Start == itemStart && strings.TrimSpace(content[brackets.Start+1:whole.Start]) != "" {
		return whole.Start
	}
	return brackets.Start
}

func frontmatterRange(content string) ByteRange {
	_, _, end, ok := markdownsyntax.FrontmatterSpan(content)
	if !ok {
		return ByteRange{}
	}
	return ByteRange{End: end}
}
