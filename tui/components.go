package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// textInput is a lightweight, zero-extra-dependency single-line text input.
type textInput struct {
	Value       string
	Placeholder string
	Cursor      int // rune offset
	Masked      bool
}

func newTextInput(initial, placeholder string) textInput {
	return textInput{
		Value:       initial,
		Placeholder: placeholder,
		Cursor:      len([]rune(initial)),
	}
}

func (ti *textInput) SetValue(v string) {
	ti.Value = v
	ti.Cursor = len([]rune(v))
}

func (ti *textInput) Update(msg tea.KeyMsg) bool {
	runes := []rune(ti.Value)
	if ti.Cursor > len(runes) {
		ti.Cursor = len(runes)
	}
	if ti.Cursor < 0 {
		ti.Cursor = 0
	}

	switch msg.Type {
	case tea.KeyLeft:
		if ti.Cursor > 0 {
			ti.Cursor--
		}
		return true
	case tea.KeyRight:
		if ti.Cursor < len(runes) {
			ti.Cursor++
		}
		return true
	case tea.KeyHome, tea.KeyCtrlA:
		ti.Cursor = 0
		return true
	case tea.KeyEnd, tea.KeyCtrlE:
		ti.Cursor = len(runes)
		return true
	case tea.KeyCtrlU:
		ti.Value = string(runes[ti.Cursor:])
		ti.Cursor = 0
		return true
	case tea.KeyCtrlW:
		if ti.Cursor == 0 {
			return true
		}
		i := ti.Cursor - 1
		for i > 0 && runes[i] == ' ' {
			i--
		}
		for i > 0 && runes[i-1] != ' ' {
			i--
		}
		ti.Value = string(append(runes[:i:i], runes[ti.Cursor:]...))
		ti.Cursor = i
		return true
	case tea.KeyBackspace:
		if ti.Cursor > 0 {
			ti.Value = string(append(runes[:ti.Cursor-1:ti.Cursor-1], runes[ti.Cursor:]...))
			ti.Cursor--
		}
		return true
	case tea.KeyDelete:
		if ti.Cursor < len(runes) {
			ti.Value = string(append(runes[:ti.Cursor:ti.Cursor], runes[ti.Cursor+1:]...))
		}
		return true
	case tea.KeySpace:
		runes = append(runes[:ti.Cursor:ti.Cursor], append([]rune{' '}, runes[ti.Cursor:]...)...)
		ti.Value = string(runes)
		ti.Cursor++
		return true
	case tea.KeyRunes:
		if len(msg.Runes) > 0 {
			inserted := make([]rune, 0, len(runes)+len(msg.Runes))
			inserted = append(inserted, runes[:ti.Cursor]...)
			inserted = append(inserted, msg.Runes...)
			inserted = append(inserted, runes[ti.Cursor:]...)
			ti.Value = string(inserted)
			ti.Cursor += len(msg.Runes)
			return true
		}
	}
	return false
}

func (ti textInput) Render(focused bool, maxWidth int) string {
	if ti.Value == "" && !focused && ti.Placeholder != "" {
		return styleMuted.Render(truncateDisplay(ti.Placeholder, maxWidth))
	}
	display := ti.Value
	if ti.Masked && display != "" {
		display = strings.Repeat("*", len([]rune(display)))
	}
	if !focused {
		return truncateDisplay(display, maxWidth)
	}
	runes := []rune(display)
	c := ti.Cursor
	if c > len(runes) {
		c = len(runes)
	}
	before := string(runes[:c])
	after := string(runes[c:])
	rendered := before + "█" + after
	if maxWidth > 0 && len([]rune(rendered)) > maxWidth {
		return truncateDisplay(rendered, maxWidth)
	}
	return rendered
}

// formFieldKind defines field input behavior inside modal forms.
type formFieldKind int

const (
	fieldText formFieldKind = iota
	fieldBool
	fieldSelect
)

type formField struct {
	Key         string
	Label       string
	Kind        formFieldKind
	Input       textInput
	BoolVal     bool
	Options     []string
	OptionIndex int
	Required    bool
}

func (f *formField) Value() string {
	switch f.Kind {
	case fieldBool:
		if f.BoolVal {
			return "true"
		}
		return "false"
	case fieldSelect:
		if len(f.Options) == 0 {
			return ""
		}
		return f.Options[f.OptionIndex%len(f.Options)]
	default:
		return strings.TrimSpace(f.Input.Value)
	}
}

type modalForm struct {
	Kind        string // "init", "add-resource", "add-group", "add-repo", "create-mr", "create-tag"
	Title       string
	Description string
	Fields      []formField
	Focus       int
	ErrMsg      string
	SubmitLabel string
	// Payload holds context needed when submitting the form.
	MRDraft    *MRDraft
	TagPreview *TagPreview
}

func (f *modalForm) fieldMap() map[string]string {
	out := make(map[string]string, len(f.Fields))
	for _, field := range f.Fields {
		out[field.Key] = field.Value()
	}
	return out
}

func (f *modalForm) boolValue(key string) bool {
	for _, field := range f.Fields {
		if field.Key == key {
			return field.BoolVal
		}
	}
	return false
}

// scrollText tracks scrolling over a list of lines inside a modal or log viewer.
type scrollText struct {
	Title      string
	Subtitle   string
	Lines      []string
	Offset     int
	FollowPath string // non-empty when tailing a live service log
	FollowPos  int64
}

func (s *scrollText) Clamp(viewHeight int) {
	if viewHeight < 1 {
		viewHeight = 1
	}
	maxOffset := len(s.Lines) - viewHeight
	if maxOffset < 0 {
		maxOffset = 0
	}
	if s.Offset > maxOffset {
		s.Offset = maxOffset
	}
	if s.Offset < 0 {
		s.Offset = 0
	}
}

func (s *scrollText) ScrollToBottom(viewHeight int) {
	if viewHeight < 1 {
		viewHeight = 1
	}
	if len(s.Lines) > viewHeight {
		s.Offset = len(s.Lines) - viewHeight
	} else {
		s.Offset = 0
	}
}
