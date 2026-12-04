package license

import "context"

type componentRunKey struct{}

func WithComponentRun(ctx context.Context, run *DesktopRun) context.Context {
	return context.WithValue(ctx, componentRunKey{}, run)
}

func ComponentRun(ctx context.Context) *DesktopRun {
	run, _ := ctx.Value(componentRunKey{}).(*DesktopRun)
	return run
}
