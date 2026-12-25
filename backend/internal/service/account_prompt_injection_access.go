package service

import (
	"context"
	"maps"
)

// Observer account editors do not own the administrator's prompt policy. Strip
// it before request intent is captured so the repository retains the locked row.
func accountPromptInjectionWritableExtra(ctx context.Context, extra map[string]any) map[string]any {
	if _, observer := ObserverGroupIDs(ctx); !observer {
		return extra
	}
	cloned := maps.Clone(extra)
	delete(cloned, AccountPromptInjectionExtraKey)
	return cloned
}
