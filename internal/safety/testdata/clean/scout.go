package clean

import (
	"context"
	"strings"
)

type rdsAPI interface {
	DescribeDBInstances(ctx context.Context, in string) (string, error)
	ListTagsForResource(ctx context.Context, in string) (string, error)
	GetBucketVersioning(ctx context.Context, in string) (string, error)
}

func collect(ctx context.Context, c rdsAPI, m map[string]int) string {
	out, _ := c.DescribeDBInstances(ctx, "x")
	delete(m, "k")                          // builtin, not an API call
	out = strings.Replace(out, "a", "b", 1) // stdlib helper, not a mutation
	out = strings.ReplaceAll(out, "c", "d")
	updated := len(out) // identifiers merely starting with a verb-like word are fine
	_ = updated
	return out
}
