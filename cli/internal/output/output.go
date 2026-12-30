package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/itchyny/gojq"
	"github.com/lavieAll/elasticvue/cli/internal/es"
	"gopkg.in/yaml.v3"
)

const (
	FormatTable  = "table"
	FormatJSON   = "json"
	FormatYAML   = "yaml"
	FormatNDJSON = "ndjson"
	FormatCSV    = "csv"
	FormatTSV    = "tsv"
)

var ValidFormats = []string{FormatTable, FormatJSON, FormatYAML, FormatNDJSON, FormatCSV, FormatTSV}

type Table struct {
	Columns []string
	Rows    [][]string
	Wide    bool
}

type Options struct {
	Format    string
	Fields    []string
	NoHeaders bool
	NoColor   bool
	JQ        string
	Out       io.Writer
	Err       io.Writer
}

func NewOptions() *Options {
	return &Options{Format: FormatTable, Out: os.Stdout, Err: os.Stderr}
}

func IsValidFormat(format string) bool {
	for _, candidate := range ValidFormats {
		if candidate == format {
			return true
		}
	}
	return false
}

func (o *Options) writer() io.Writer {
	if o.Out == nil {
		return os.Stdout
	}
	return o.Out
}

func (o *Options) Emit(value any, table Table) error {
	table = filterFields(table, o.Fields)
	if o.JQ != "" {
		data, err := o.jsonBytes(value)
		if err != nil {
			return err
		}
		return o.emitJQ(data)
	}
	switch o.Format {
	case FormatJSON:
		data, err := o.jsonBytes(value)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(o.writer(), string(data))
		return err
	case FormatYAML:
		normalized, err := normalize(value)
		if err != nil {
			return err
		}
		data, err := yaml.Marshal(normalized)
		if err != nil {
			return err
		}
		_, err = o.writer().Write(data)
		return err
	case FormatNDJSON:
		return o.emitNDJSON(value)
	case FormatCSV:
		return writeDelimited(o.writer(), table, o.NoHeaders, ',')
	case FormatTSV:
		return writeDelimited(o.writer(), table, o.NoHeaders, '\t')
	default:
		return writeTable(o.writer(), table, o.NoHeaders)
	}
}

func (o *Options) jsonBytes(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return nil, fmt.Errorf("cannot encode output as json: %w", err)
	}
	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}

func (o *Options) emitNDJSON(value any) error {
	items, ok := value.([]any)
	if !ok {
		if list, listOK := value.([]map[string]any); listOK {
			items = make([]any, 0, len(list))
			for _, item := range list {
				items = append(items, item)
			}
		} else {
			items = []any{value}
		}
	}
	for _, item := range items {
		var buffer bytes.Buffer
		encoder := json.NewEncoder(&buffer)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(item); err != nil {
			return fmt.Errorf("cannot encode output as ndjson: %w", err)
		}
		if _, err := fmt.Fprint(o.writer(), buffer.String()); err != nil {
			return err
		}
	}
	return nil
}

func (o *Options) emitJQ(data []byte) error {
	query, err := gojq.Parse(o.JQ)
	if err != nil {
		return fmt.Errorf("invalid jq expression: %w", err)
	}
	var input any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&input); err != nil {
		return fmt.Errorf("cannot decode json for jq: %w", err)
	}
	input = NormalizeNumbers(input)
	iter := query.Run(input)
	for {
		result, ok := iter.Next()
		if !ok {
			break
		}
		if runErr, isErr := result.(error); isErr {
			return fmt.Errorf("jq error: %w", runErr)
		}
		var buffer bytes.Buffer
		encoder := json.NewEncoder(&buffer)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result); err != nil {
			return err
		}
		if _, err := fmt.Fprint(o.writer(), buffer.String()); err != nil {
			return err
		}
	}
	return nil
}

func filterFields(table Table, fields []string) Table {
	if len(fields) == 0 || len(table.Columns) == 0 {
		return table
	}
	indexByColumn := map[string]int{}
	for index, column := range table.Columns {
		indexByColumn[strings.ToLower(column)] = index
	}
	columns := make([]string, 0, len(fields))
	indices := make([]int, 0, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		index, ok := indexByColumn[strings.ToLower(field)]
		if !ok {
			continue
		}
		columns = append(columns, table.Columns[index])
		indices = append(indices, index)
	}
	if len(indices) == 0 {
		return table
	}
	rows := make([][]string, 0, len(table.Rows))
	for _, row := range table.Rows {
		projected := make([]string, 0, len(indices))
		for _, index := range indices {
			if index < len(row) {
				projected = append(projected, row[index])
			} else {
				projected = append(projected, "")
			}
		}
		rows = append(rows, projected)
	}
	return Table{Columns: columns, Rows: rows}
}

func normalize(value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("cannot normalize output: %w", err)
	}
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	return NormalizeNumbers(decoded), nil
}

func NormalizeNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		if integer, err := v.Int64(); err == nil {
			return integer
		}
		if float, err := v.Float64(); err == nil {
			return float
		}
		return v.String()
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = NormalizeNumbers(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for index, item := range v {
			out[index] = NormalizeNumbers(item)
		}
		return out
	default:
		return value
	}
}

func writeDelimited(w io.Writer, table Table, noHeaders bool, delimiter rune) error {
	var builder strings.Builder
	writeRow := func(row []string) {
		for index, cell := range row {
			if index > 0 {
				builder.WriteRune(delimiter)
			}
			builder.WriteString(escapeDelimited(cell, delimiter))
		}
		builder.WriteString("\n")
	}
	if !noHeaders && len(table.Columns) > 0 {
		writeRow(table.Columns)
	}
	for _, row := range table.Rows {
		writeRow(row)
	}
	_, err := io.WriteString(w, builder.String())
	return err
}

func escapeDelimited(cell string, delimiter rune) string {
	if !strings.ContainsRune(cell, delimiter) && !strings.ContainsAny(cell, "\"\n\r") {
		return cell
	}
	escaped := strings.ReplaceAll(cell, "\"", "\"\"")
	return "\"" + escaped + "\""
}

func writeTable(w io.Writer, table Table, noHeaders bool) error {
	if len(table.Columns) == 0 {
		return nil
	}
	maxWidth := 60
	if table.Wide {
		maxWidth = 0
	}
	widths := make([]int, len(table.Columns))
	for index, column := range table.Columns {
		widths[index] = runeLen(column)
	}
	for _, row := range table.Rows {
		for index := range table.Columns {
			if index >= len(row) {
				continue
			}
			if length := runeLen(row[index]); length > widths[index] {
				widths[index] = length
			}
		}
	}
	if maxWidth > 0 {
		for index := range widths {
			if widths[index] > maxWidth {
				widths[index] = maxWidth
			}
		}
	}

	var builder strings.Builder
	if !noHeaders {
		for index, column := range table.Columns {
			if index > 0 {
				builder.WriteString("  ")
			}
			builder.WriteString(pad(column, widths[index], false))
		}
		builder.WriteString("\n")
		for index := range table.Columns {
			if index > 0 {
				builder.WriteString("  ")
			}
			builder.WriteString(strings.Repeat("-", widths[index]))
		}
		builder.WriteString("\n")
	}
	for _, row := range table.Rows {
		for index := range table.Columns {
			if index > 0 {
				builder.WriteString("  ")
			}
			cell := ""
			if index < len(row) {
				cell = row[index]
			}
			builder.WriteString(pad(cell, widths[index], isNumeric(cell)))
		}
		builder.WriteString("\n")
	}
	_, err := io.WriteString(w, builder.String())
	return err
}

func pad(value string, width int, right bool) string {
	length := runeLen(value)
	if length > width {
		value = truncateRunes(value, width)
		length = runeLen(value)
	}
	spaces := strings.Repeat(" ", width-length)
	if right {
		return spaces + value
	}
	return value + spaces
}

func runeLen(value string) int {
	count := 0
	for range value {
		count++
	}
	return count
}

func truncateRunes(value string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= width {
		return value
	}
	if width == 1 {
		return string(runes[:1])
	}
	return string(runes[:width-1]) + "~"
}

func isNumeric(value string) bool {
	trimmed := strings.TrimSuffix(strings.TrimSpace(value), "%")
	if trimmed == "" || trimmed == "-" {
		return false
	}
	_, err := strconv.ParseFloat(trimmed, 64)
	return err == nil
}

func PrintError(w io.Writer, err error, format string) {
	if w == nil || err == nil {
		return
	}
	code := es.ExitCode(err)
	kind := es.KindOf(err)
	message := es.MessageOf(err)
	hint := es.HintOf(err)
	if format == "json" {
		payload := map[string]any{"code": code, "kind": kind, "message": message}
		if hint != "" {
			payload["hint"] = hint
		}
		data, marshalErr := json.Marshal(payload)
		if marshalErr == nil {
			fmt.Fprintf(w, "%s\n", data)
			return
		}
	}
	fmt.Fprintf(w, "error: %s: %s\n", kind, message)
	if hint != "" {
		fmt.Fprintf(w, "hint: %s\n", hint)
	}
}
