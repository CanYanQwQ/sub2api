package service

import (
	"context"
	"strings"
)

// DiscoverPromptInjectionModels only reads the upstream catalog. In particular,
// it does not apply mappings or persist model capability/quality observations.
func (s *AccountTestService) DiscoverPromptInjectionModels(ctx context.Context, account *Account) (*UpstreamModelCatalog, error) {
	return s.fetchWhitelistCatalog(ctx, account)
}

// NormalizePromptInjectionUpstreamModelID accepts an already upstream-side ID.
// Do not apply account mappings again: a->b and b->c must keep a's target b.
func NormalizePromptInjectionUpstreamModelID(account *Account, model string) string {
	model = strings.TrimSpace(model)
	if account != nil && (account.IsExcelBPSEnabledForModel(model) ||
		(account.IsOpenAIPassthroughEnabled() && !shouldForwardOpenAIResponsesViaRawChatCompletions(account))) {
		return model
	}
	return normalizeOpenAIModelForUpstream(account, model)
}
