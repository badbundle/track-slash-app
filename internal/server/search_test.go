package server

import (
	"testing"

	"github.com/bradleymackey/track-slash/internal/store"
)

// The API offers a next page only when the search would accept its offset.
func TestSearchNextOffset(t *testing.T) {
	max := store.SearchMaxIssueOffset
	for _, tt := range []struct {
		name             string
		offset, returned int
		more             bool
		want             int // -1 for none
	}{
		{name: "more", offset: 0, returned: 20, more: true, want: 20},
		{name: "last page", offset: 20, returned: 7, more: false, want: -1},
		{name: "empty page", offset: 40, returned: 0, more: true, want: -1},
		{name: "reaches the cap", offset: max - 50, returned: 50, more: true, want: max},
		{name: "past the cap", offset: max - 10, returned: 50, more: true, want: -1},
	} {
		got := searchNextOffset(tt.offset, tt.returned, tt.more)
		if (got == nil) != (tt.want < 0) || (got != nil && *got != tt.want) {
			t.Errorf("%s: next = %v, want %d", tt.name, got, tt.want)
		}
	}
}
