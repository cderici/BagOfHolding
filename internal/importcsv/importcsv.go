// Package importcsv reads the CSV file of "depot admin import" into rows
// for the item rules.
package importcsv

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/cderici/depot/internal/items"
)

// Header is the first record of every import file.
var Header = []string{"number", "owners", "category", "tags", "location", "contents"}

// byteOrderMark is what spreadsheet programs put before a UTF-8 file.
const byteOrderMark = "\xef\xbb\xbf"

// Parse reads an import file: RFC 4180 CSV with Header first and six
// cells in every row. Owners and tags are separated by ";". It returns
// the rows and the file's problems: a missing or wrong header, a row
// with another number of cells, a number cell that isn't a number, and a
// CSV syntax error, after which it stops and returns the rows before it.
// A row with a problem is left out of the rows; items.CheckImport takes
// the problems too, so the file is refused. The error reports a failed
// read only.
func Parse(r io.Reader) ([]items.ImportRow, []items.Problem, error) {
	br := bufio.NewReader(r)
	b, err := br.Peek(len(byteOrderMark))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err
	}
	if string(b) == byteOrderMark {
		br.Discard(len(byteOrderMark))
	}
	cr := csv.NewReader(br)
	cr.FieldsPerRecord = -1 // a wrong count is a problem of its row
	header, err := cr.Read()
	if p, err := failure(err); p != nil || err != nil {
		return nil, p, err
	}
	if header == nil {
		return nil, []items.Problem{{Lines: []int{1}, Message: "the file is empty; its first line must be the header " + strings.Join(Header, ",")}}, nil
	}
	if !slices.Equal(header, Header) {
		line, _ := cr.FieldPos(0)
		return nil, []items.Problem{{Lines: []int{line}, Message: "the header must be " + strings.Join(Header, ",")}}, nil
	}
	var rows []items.ImportRow
	var problems []items.Problem
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return rows, problems, nil
		}
		if p, err := failure(err); err != nil {
			return nil, nil, err
		} else if p != nil {
			return rows, append(problems, p...), nil
		}
		line, _ := cr.FieldPos(0)
		problem := func(format string, args ...any) {
			problems = append(problems, items.Problem{Lines: []int{line}, Message: fmt.Sprintf(format, args...)})
		}
		if len(rec) != len(Header) {
			cells := "cells"
			if len(rec) == 1 {
				cells = "cell"
			}
			problem("the row has %d %s; it needs %d", len(rec), cells, len(Header))
			continue
		}
		number, ok := parseNumber(rec[0])
		if !ok {
			problem("number must be a whole number from 0 to %d, written in digits", items.MaxNumber)
			continue
		}
		rows = append(rows, items.ImportRow{Line: line, Fields: items.Fields{
			Number: number, Owners: strings.Split(rec[1], ";"), Category: rec[2],
			Tags: strings.Split(rec[3], ";"), Location: rec[4], Contents: rec[5],
		}})
	}
}

// failure sorts an error of csv.Reader.Read: nothing for nil and io.EOF,
// a problem for a syntax error, and the error itself for a failed read.
func failure(err error) ([]items.Problem, error) {
	var pe *csv.ParseError
	switch {
	case err == nil, errors.Is(err, io.EOF):
		return nil, nil
	case errors.As(err, &pe):
		// The record's first line, and the line of the error when it is
		// another one (an unclosed quote ends at the end of the file).
		lines := slices.Compact([]int{pe.StartLine, pe.Line})
		return []items.Problem{{Lines: lines, Message: fmt.Sprintf("%v; the lines after it were not checked", pe.Err)}}, nil
	default:
		return nil, err
	}
}

// parseNumber reads a number cell: empty (after trimming spaces) for no
// number, or a whole number from 0 to MaxNumber in decimal digits.
// Leading zeros are allowed, as in the number search ("007" is 7).
func parseNumber(s string) (*int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, true
	}
	if strings.Trim(s, "0123456789") != "" {
		return nil, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > items.MaxNumber {
		return nil, false
	}
	return &n, true
}
