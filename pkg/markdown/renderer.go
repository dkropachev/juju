// Package markdown provides a streaming terminal markdown renderer
// that converts markdown text to ANSI-styled terminal output, matching
// juju's streamdown rendering pipeline.
package markdown

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// ANSI escape codes matching juju's dark theme.
const (
	reset         = "\033[0m"
	bold          = "\033[1m"
	dim           = "\033[2m"
	italic        = "\033[3m"
	underline     = "\033[4m"
	strikethrough = "\033[9m"

	fgRed         = "\033[31m"
	fgGreen       = "\033[32m"
	fgYellow      = "\033[33m"
	fgBlue        = "\033[34m"
	fgMagenta     = "\033[35m"
	fgCyan        = "\033[36m"
	fgWhite       = "\033[37m"
	fgBrightBlack = "\033[90m"
)

// List bullet styles matching juju's cycling glyphs.
var dashBullets = []string{"•", "◦", "▪", "‣"}

// StreamRenderer renders markdown tokens to the terminal as they stream in.
// It buffers partial lines and processes complete lines.
type StreamRenderer struct {
	out       io.Writer
	termWidth int

	// Line buffer for accumulating partial lines from streaming tokens
	lineBuf strings.Builder

	// Parser state
	inCodeBlock     bool
	codeLang        string
	codeLines       []string
	inBlockquote    bool
	inTable         bool
	tableRows       [][]string
	tableAligns     []int // 0=left, 1=center, 2=right
	tableHeaderDone bool
	listDepth       int
	listCounters    []int // 0 = unordered, >0 = ordered counter
	prevLineBlank   bool
	lineNum         int // total lines rendered
}

// NewStreamRenderer creates a new streaming markdown renderer.
func NewStreamRenderer(out io.Writer) *StreamRenderer {
	w := getTermWidth()
	if w <= 0 {
		w = 80
	}
	return &StreamRenderer{
		out:       out,
		termWidth: w,
	}
}

// Write processes streaming markdown content, rendering complete lines immediately.
func (r *StreamRenderer) Write(text string) {
	r.lineBuf.WriteString(text)

	for {
		s := r.lineBuf.String()
		idx := strings.Index(s, "\n")
		if idx < 0 {
			break
		}
		line := s[:idx]
		r.lineBuf.Reset()
		r.lineBuf.WriteString(s[idx+1:])
		r.processLine(line)
	}
}

// Reset clears all state for a new conversation turn.
func (r *StreamRenderer) Reset() {
	r.lineBuf.Reset()
	r.inCodeBlock = false
	r.codeLang = ""
	r.codeLines = nil
	r.inBlockquote = false
	r.inTable = false
	r.tableRows = nil
	r.tableAligns = nil
	r.tableHeaderDone = false
	r.listDepth = 0
	r.listCounters = nil
	r.prevLineBlank = false
	r.lineNum = 0
}

// Flush renders any remaining buffered content.
func (r *StreamRenderer) Flush() {
	remaining := r.lineBuf.String()
	if remaining != "" {
		r.lineBuf.Reset()
		if r.inCodeBlock {
			r.codeLines = append(r.codeLines, remaining)
			r.flushCodeBlock()
		} else {
			r.writeInline(remaining)
		}
	} else if r.inCodeBlock {
		r.flushCodeBlock()
	}
	if r.inTable {
		r.flushTable()
	}
}

func (r *StreamRenderer) processLine(line string) {
	// Code block fence detection
	if strings.HasPrefix(strings.TrimSpace(line), "```") {
		if r.inCodeBlock {
			r.flushCodeBlock()
			return
		}
		// Start code block
		r.inCodeBlock = true
		r.codeLang = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "```"))
		r.codeLines = nil
		return
	}

	if r.inCodeBlock {
		r.codeLines = append(r.codeLines, line)
		return
	}

	trimmed := strings.TrimSpace(line)

	// Table detection
	if strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") {
		if !r.inTable {
			r.inTable = true
			r.tableRows = nil
			r.tableAligns = nil
			r.tableHeaderDone = false
		}
		r.processTableRow(trimmed)
		return
	} else if r.inTable {
		r.flushTable()
	}

	// Blank line
	if trimmed == "" {
		if r.inBlockquote {
			r.inBlockquote = false
		}
		if r.listDepth > 0 {
			r.listDepth = 0
			r.listCounters = nil
		}
		if !r.prevLineBlank {
			fmt.Fprintln(r.out)
			r.prevLineBlank = true
		}
		return
	}

	r.prevLineBlank = false

	// Horizontal rule
	if isHorizontalRule(trimmed) {
		fmt.Fprintf(r.out, "%s%s%s\n", fgBrightBlack, strings.Repeat("─", r.termWidth), reset)
		return
	}

	// Headers
	if level, content := parseHeader(trimmed); level > 0 {
		r.renderHeader(level, content)
		return
	}

	// Blockquote
	if strings.HasPrefix(trimmed, "> ") || trimmed == ">" {
		r.inBlockquote = true
		content := strings.TrimPrefix(trimmed, "> ")
		if content == ">" {
			content = ""
		}
		fmt.Fprintf(r.out, "  %s│%s ", fgBrightBlack, reset)
		r.writeInline(content)
		fmt.Fprintln(r.out)
		return
	}

	// List items
	if indent, bullet, content, ordered, num := parseListItem(line); bullet != "" {
		depth := indent/2 + 1
		if depth > r.listDepth {
			for depth > len(r.listCounters) {
				if ordered {
					r.listCounters = append(r.listCounters, num-1)
				} else {
					r.listCounters = append(r.listCounters, 0)
				}
			}
			r.listDepth = depth
		}

		margin := strings.Repeat("  ", depth-1)
		if ordered {
			if depth <= len(r.listCounters) {
				r.listCounters[depth-1]++
			}
			counter := num
			if depth <= len(r.listCounters) {
				counter = r.listCounters[depth-1]
			}
			fmt.Fprintf(r.out, "  %s%s%d.%s ", margin, fgCyan, counter, reset)
		} else {
			glyph := dashBullets[(depth-1)%len(dashBullets)]
			fmt.Fprintf(r.out, "  %s%s%s%s ", margin, fgCyan, glyph, reset)
		}
		r.writeInline(content)
		fmt.Fprintln(r.out)
		return
	}

	// Continuation in blockquote
	if r.inBlockquote {
		fmt.Fprintf(r.out, "  %s│%s ", fgBrightBlack, reset)
		r.writeInline(trimmed)
		fmt.Fprintln(r.out)
		return
	}

	// Regular paragraph text
	r.writeInline(trimmed)
	fmt.Fprintln(r.out)
}

// writeInline renders inline markdown formatting within a line.
func (r *StreamRenderer) writeInline(text string) {
	out := renderInline(text)
	fmt.Fprint(r.out, out)
}

// renderInline converts inline markdown to ANSI-styled text.
func renderInline(text string) string {
	var buf strings.Builder

	i := 0
	runes := []rune(text)
	n := len(runes)

	for i < n {
		ch := runes[i]

		// Escape sequences: \* \_ \` etc.
		if ch == '\\' && i+1 < n {
			buf.WriteRune(runes[i+1])
			i += 2
			continue
		}

		// Bold+Italic: ***text***
		if ch == '*' && i+2 < n && runes[i+1] == '*' && runes[i+2] == '*' {
			if end := findClosing(runes, i+3, "***"); end >= 0 {
				inner := string(runes[i+3 : end])
				buf.WriteString(bold + italic + renderInline(inner) + reset)
				i = end + 3
				continue
			}
		}

		// Bold: **text**
		if ch == '*' && i+1 < n && runes[i+1] == '*' {
			if end := findClosing(runes, i+2, "**"); end >= 0 {
				inner := string(runes[i+2 : end])
				buf.WriteString(bold + renderInline(inner) + reset)
				i = end + 2
				continue
			}
		}

		// Italic: *text*
		if ch == '*' && i+1 < n && runes[i+1] != '*' && runes[i+1] != ' ' {
			if end := findClosingRune(runes, i+1, '*'); end >= 0 && runes[end-1] != ' ' {
				inner := string(runes[i+1 : end])
				buf.WriteString(italic + renderInline(inner) + reset)
				i = end + 1
				continue
			}
		}

		// Strikethrough: ~~text~~
		if ch == '~' && i+1 < n && runes[i+1] == '~' {
			if end := findClosing(runes, i+2, "~~"); end >= 0 {
				inner := string(runes[i+2 : end])
				buf.WriteString(strikethrough + dim + inner + reset)
				i = end + 2
				continue
			}
		}

		// Inline code: `code`
		if ch == '`' && (i+1 >= n || runes[i+1] != '`') {
			if end := findClosingRune(runes, i+1, '`'); end >= 0 {
				code := string(runes[i+1 : end])
				buf.WriteString(fgYellow + code + reset)
				i = end + 1
				continue
			}
		}

		// Links: [text](url)
		if ch == '[' {
			if textEnd, url := parseInlineLink(runes, i); textEnd >= 0 {
				linkText := string(runes[i+1 : textEnd])
				// OSC 8 hyperlink
				buf.WriteString("\033]8;;")
				buf.WriteString(url)
				buf.WriteString("\033\\")
				buf.WriteString(underline + fgCyan + linkText + reset)
				buf.WriteString("\033]8;;\033\\")
				buf.WriteString(" ")
				buf.WriteString(dim + fgBlue + "(" + url + ")" + reset)
				i = textEnd + 2 + len([]rune(url)) + 1 // skip past ](url)
				continue
			}
		}

		buf.WriteRune(ch)
		i++
	}

	return buf.String()
}

// renderHeader renders a heading with juju's color scheme.
func (r *StreamRenderer) renderHeader(level int, content string) {
	// H1 and H2 get an extra blank line before them
	if level <= 2 && r.lineNum > 0 {
		fmt.Fprintln(r.out)
	}

	prefix := strings.Repeat("#", level)
	var colorCode string
	switch level {
	case 1:
		colorCode = bold + fgMagenta
		content = strings.ToUpper(content)
	case 2:
		colorCode = bold + fgBlue
	case 3:
		colorCode = bold + fgCyan
	case 4:
		colorCode = bold + fgGreen
	case 5:
		colorCode = bold + fgYellow
	case 6:
		colorCode = bold + fgWhite
	}

	// Prefix is dimmed + heading color, content is heading color
	fmt.Fprintf(r.out, "%s%s%s%s %s%s%s\n", dim, colorCode, prefix, reset, colorCode, renderInline(content), reset)
	r.lineNum++
}

// flushCodeBlock renders a completed code block with syntax highlighting.
func (r *StreamRenderer) flushCodeBlock() {
	r.inCodeBlock = false
	code := strings.Join(r.codeLines, "\n")
	r.codeLines = nil

	// Language label
	if r.codeLang != "" {
		fmt.Fprintf(r.out, "  %s%s%s%s\n", italic, fgBrightBlack, r.codeLang, reset)
	}

	highlighted := highlightCode(code, r.codeLang)
	lines := strings.Split(highlighted, "\n")
	for _, line := range lines {
		fmt.Fprintf(r.out, "  %s\n", line)
	}
	r.codeLang = ""
}

// processTableRow accumulates a table row for later rendering.
func (r *StreamRenderer) processTableRow(line string) {
	cells := parseTableCells(line)

	// Check if this is a separator row (---|---|---)
	if len(cells) > 0 && isSeparatorRow(cells) {
		r.tableAligns = make([]int, len(cells))
		for i, cell := range cells {
			cell = strings.TrimSpace(cell)
			left := strings.HasPrefix(cell, ":")
			right := strings.HasSuffix(cell, ":")
			if left && right {
				r.tableAligns[i] = 1 // center
			} else if right {
				r.tableAligns[i] = 2 // right
			}
		}
		r.tableHeaderDone = true
		return
	}

	r.tableRows = append(r.tableRows, cells)
}

// flushTable renders the accumulated table with box-drawing borders.
func (r *StreamRenderer) flushTable() {
	r.inTable = false
	if len(r.tableRows) == 0 {
		return
	}

	// Calculate column widths
	numCols := 0
	for _, row := range r.tableRows {
		if len(row) > numCols {
			numCols = len(row)
		}
	}
	widths := make([]int, numCols)
	for _, row := range r.tableRows {
		for i, cell := range row {
			w := visibleLen(cell)
			if w > widths[i] {
				widths[i] = w
			}
		}
	}

	bc := fgBrightBlack // border color

	// Top border: ┌─┬─┐
	r.writeTableBorder(bc, "┌", "┬", "┐", widths)

	for rowIdx, row := range r.tableRows {
		// Row content: │ cell │ cell │
		fmt.Fprintf(r.out, "  %s│%s", bc, reset)
		for i := 0; i < numCols; i++ {
			cell := ""
			if i < len(row) {
				cell = strings.TrimSpace(row[i])
			}
			padded := padCell(cell, widths[i])
			if rowIdx == 0 && r.tableHeaderDone {
				fmt.Fprintf(r.out, " %s%s%s ", bold, padded, reset)
			} else {
				fmt.Fprintf(r.out, " %s ", padded)
			}
			fmt.Fprintf(r.out, "%s│%s", bc, reset)
		}
		fmt.Fprintln(r.out)

		// After header row: ├─┼─┤
		if rowIdx == 0 && r.tableHeaderDone {
			r.writeTableBorder(bc, "├", "┼", "┤", widths)
		}
	}

	// Bottom border: └─┴─┘
	r.writeTableBorder(bc, "└", "┴", "┘", widths)

	r.tableRows = nil
	r.tableAligns = nil
	r.tableHeaderDone = false
}

func (r *StreamRenderer) writeTableBorder(bc, left, mid, right string, widths []int) {
	fmt.Fprintf(r.out, "  %s%s", bc, left)
	for i, w := range widths {
		fmt.Fprint(r.out, strings.Repeat("─", w+2))
		if i < len(widths)-1 {
			fmt.Fprint(r.out, mid)
		}
	}
	fmt.Fprintf(r.out, "%s%s\n", right, reset)
}

// Parsing helpers

func parseHeader(line string) (int, string) {
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0, ""
	}
	if level < len(line) && line[level] == ' ' {
		return level, strings.TrimSpace(line[level+1:])
	}
	return 0, ""
}

func isHorizontalRule(line string) bool {
	line = strings.TrimSpace(line)
	if len(line) < 3 {
		return false
	}
	ch := line[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	for _, c := range line {
		if c != rune(ch) && c != ' ' {
			return false
		}
	}
	return true
}

func parseListItem(line string) (indent int, bullet string, content string, ordered bool, num int) {
	// Count leading spaces
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	rest := line[indent:]

	// Unordered: - item, * item, + item
	if len(rest) >= 2 && (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && rest[1] == ' ' {
		// Make sure lone "---" etc. aren't treated as list items
		if rest[0] == '-' && isHorizontalRule(rest) {
			return 0, "", "", false, 0
		}
		return indent, string(rest[0]), rest[2:], false, 0
	}

	// Checkbox: - [x] or - [ ]
	if len(rest) >= 5 && rest[0] == '-' && rest[1] == ' ' && rest[2] == '[' {
		if rest[3] == 'x' || rest[3] == 'X' {
			return indent, "[x]", rest[5:], false, 0
		}
		if rest[3] == ' ' && rest[4] == ']' {
			return indent, "[ ]", rest[5:], false, 0
		}
	}

	// Ordered: 1. item, 2. item
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i > 0 && i < len(rest) && rest[i] == '.' && i+1 < len(rest) && rest[i+1] == ' ' {
		n := 0
		for _, c := range rest[:i] {
			n = n*10 + int(c-'0')
		}
		return indent, "N.", rest[i+2:], true, n
	}

	return 0, "", "", false, 0
}

func parseTableCells(line string) []string {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "|") {
		line = line[1:]
	}
	if strings.HasSuffix(line, "|") {
		line = line[:len(line)-1]
	}
	return strings.Split(line, "|")
}

func isSeparatorRow(cells []string) bool {
	for _, cell := range cells {
		cell = strings.TrimSpace(cell)
		cell = strings.TrimPrefix(cell, ":")
		cell = strings.TrimSuffix(cell, ":")
		if cell == "" || strings.Trim(cell, "-") != "" {
			return false
		}
	}
	return true
}

func findClosing(runes []rune, start int, marker string) int {
	mr := []rune(marker)
	ml := len(mr)
	for i := start; i <= len(runes)-ml; i++ {
		match := true
		for j := 0; j < ml; j++ {
			if runes[i+j] != mr[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func findClosingRune(runes []rune, start int, ch rune) int {
	for i := start; i < len(runes); i++ {
		if runes[i] == ch {
			return i
		}
	}
	return -1
}

func parseInlineLink(runes []rune, start int) (textEnd int, url string) {
	// [text](url) — start is at '['
	closeBracket := findClosingRune(runes, start+1, ']')
	if closeBracket < 0 || closeBracket+1 >= len(runes) || runes[closeBracket+1] != '(' {
		return -1, ""
	}
	closeParen := findClosingRune(runes, closeBracket+2, ')')
	if closeParen < 0 {
		return -1, ""
	}
	return closeBracket, string(runes[closeBracket+2 : closeParen])
}

func padCell(text string, width int) string {
	vl := visibleLen(text)
	if vl >= width {
		return text
	}
	return text + strings.Repeat(" ", width-vl)
}

func visibleLen(s string) int {
	// Strip ANSI codes for measuring
	stripped := stripANSI(s)
	return utf8.RuneCountInString(stripped)
}

var ansiRegex = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]|\x1b\][^\x1b]*\x1b\\`)

func stripANSI(s string) string {
	return ansiRegex.ReplaceAllString(s, "")
}

// highlightCode uses chroma to syntax-highlight code.
func highlightCode(code, lang string) string {
	lexer := lexers.Get(lang)
	if lexer == nil {
		lexer = lexers.Analyse(code)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	lexer = chroma.Coalesce(lexer)

	style := styles.Get("base16-snazzy")
	if style == nil {
		style = styles.Fallback
	}

	formatter := formatters.Get("terminal256")
	if formatter == nil {
		formatter = formatters.Fallback
	}

	iterator, err := lexer.Tokenise(nil, code)
	if err != nil {
		return code
	}

	var buf strings.Builder
	if err := formatter.Format(&buf, style, iterator); err != nil {
		return code
	}
	return buf.String()
}

// getTermWidth returns the terminal width using ioctl.
func getTermWidth() int {
	type winsize struct {
		Row, Col, Xpixel, Ypixel uint16
	}
	var ws winsize
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		os.Stdout.Fd(),
		uintptr(syscall.TIOCGWINSZ),
		uintptr(unsafe.Pointer(&ws)),
	)
	if errno != 0 || ws.Col == 0 {
		return 80
	}
	return int(ws.Col)
}
