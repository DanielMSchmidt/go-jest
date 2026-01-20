package tui

import (
	"fmt"
	"io"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

type testItem struct {
	title string
}

func (t testItem) Title() string       { return t.title }
func (t testItem) Description() string { return "" }
func (t testItem) FilterValue() string { return t.title }

type testItemDelegate struct {
	selected map[string]struct{}
}

func (d testItemDelegate) Height() int                             { return 1 }
func (d testItemDelegate) Spacing() int                            { return 0 }
func (d testItemDelegate) Update(_ tea.Msg, _ *list.Model) tea.Cmd { return nil }

func (d testItemDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	test, ok := item.(testItem)
	if !ok {
		return
	}

	cursor := " "
	if index == m.Index() {
		cursor = ">"
	}

	mark := " "
	if _, ok := d.selected[test.title]; ok {
		mark = "x"
	}

	fmt.Fprintf(w, "%s [%s] %s", cursor, mark, test.title)
}
