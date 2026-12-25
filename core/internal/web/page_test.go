package web_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"flowbank/core/internal/web"
)

func TestPage(t *testing.T) {
	for name, tc := range map[string]struct {
		cursor *string
		limit  *int
		before uuid.UUID
		size   int
	}{
		"first page":  {nil, nil, uuid.Max, 20},
		"least limit": {nil, new(1), uuid.Max, 1},
		"most limit":  {nil, new(100), uuid.Max, 100},
		"next page":   {new(id), new(7), uuid.MustParse(id), 7},
	} {
		if before, size, err := web.Page(tc.cursor, tc.limit); err != nil || before != tc.before || size != tc.size {
			t.Errorf("%s: got %v, %d, %v", name, before, size, err)
		}
	}
	refused := func(t *testing.T, cursor *string, limit *int, field string) {
		t.Helper()
		_, _, err := web.Page(cursor, limit)
		var p web.Problem
		if !errors.As(err, &p) || p.Status != 422 || p.Code != "validation_failed" || len(p.Fields) != 1 || p.Fields[0].Name != field {
			t.Errorf("got %+v, want a 422 about %s", err, field)
		}
	}
	for _, limit := range []int{0, -1, 101} {
		t.Run(fmt.Sprint("limit ", limit), func(t *testing.T) { refused(t, nil, &limit, "limit") })
	}
	for _, cursor := range []string{"", "x", "{" + id + "}", "urn:uuid:" + id, strings.ReplaceAll(id, "-", ""), strings.ToUpper(id), id + " "} {
		t.Run("cursor "+cursor, func(t *testing.T) { refused(t, &cursor, nil, "cursor") })
	}
}

func TestCut(t *testing.T) {
	rows := []uuid.UUID{{3}, {2}, {1}}
	for size, want := range map[int]*string{2: new(rows[1].String()), 3: nil, 4: nil} {
		items, next := web.Cut(rows, size, func(id uuid.UUID) uuid.UUID { return id })
		if !slices.Equal(items, rows[:min(size, 3)]) || (next == nil) != (want == nil) || next != nil && *next != *want {
			t.Errorf("size %d: got %v and %v", size, items, next)
		}
	}
}
