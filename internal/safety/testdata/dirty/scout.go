package dirty

import "context"

type ec2API interface {
	DescribeInstances(ctx context.Context) error
	TerminateInstances(ctx context.Context) error
}

type pods interface {
	List(ctx context.Context) error
	Delete(ctx context.Context, name string) error
}

func run(ctx context.Context, c ec2API, p pods) {
	_ = c.TerminateInstances(ctx)
	_ = p.Delete(ctx, "web")
}
