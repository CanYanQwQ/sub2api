package service

import (
	"context"
	"maps"
)

// Existing policies are owned by the dedicated revision-checked endpoints.
// Ordinary account edits must not replay policy values from an older snapshot.
func accountPromptInjectionWritableExtra(_ context.Context, extra map[string]any) map[string]any {
	cloned := maps.Clone(extra)
	delete(cloned, AccountPromptInjectionExtraKey)
	delete(cloned, AccountPromptInjectionRevisionExtraKey)
	return cloned
}

// A newly created account may start with an administrator-provided policy, but
// its revision starts at zero independently of any exported source account.
func accountPromptInjectionCreateExtra(ctx context.Context, extra map[string]any) map[string]any {
	cloned := maps.Clone(extra)
	delete(cloned, AccountPromptInjectionRevisionExtraKey)
	if _, observer := ObserverGroupIDs(ctx); observer {
		delete(cloned, AccountPromptInjectionExtraKey)
	}
	return cloned
}
