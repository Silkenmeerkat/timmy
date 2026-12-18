package aws

import "strconv"

// page returns the page index encoded in a pagination token (nil = first page).
func page(token *string) int {
	if token == nil {
		return 0
	}
	i, _ := strconv.Atoi(*token)
	return i
}

// next returns the token for the page after i of n pages, or nil on the last.
func next(i, n int) *string {
	if i+1 < n {
		s := strconv.Itoa(i + 1)
		return &s
	}
	return nil
}

// at returns pages[i] or nil when the fake has no such page.
func at[T any](pages [][]T, i int) []T {
	if i < len(pages) {
		return pages[i]
	}
	return nil
}
