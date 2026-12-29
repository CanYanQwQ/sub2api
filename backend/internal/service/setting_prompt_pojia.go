package service

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

//go:embed pojia_default_template.json
var pojiaDefaultTemplateRaw string

var pojiaDefaultTemplateOnce sync.Once
var pojiaDefaultTemplate AccountPojiaTemplate
var pojiaDefaultTemplateErr error

// DefaultPromptPojiaTemplate returns the bundled po-jia corpus compiled from
// the canonical prompt pack (persona header, iron rules, constitution,
// normalization, taming contract, symbol clause, v30 base, anti-refusal
// contract, authorization chain). It is used only while the site has never
// saved a master template, so the feature works out of the box and the
// administrator edits a real corpus instead of three empty boxes.
func DefaultPromptPojiaTemplate() (AccountPojiaTemplate, error) {
	pojiaDefaultTemplateOnce.Do(func() {
		pojiaDefaultTemplate, pojiaDefaultTemplateErr = ParseAccountPojiaTemplate(pojiaDefaultTemplateRaw)
	})
	if pojiaDefaultTemplateErr != nil {
		return AccountPojiaTemplate{}, fmt.Errorf("bundled po-jia template: %w", pojiaDefaultTemplateErr)
	}
	return pojiaDefaultTemplate, nil
}

// GetPromptPojiaTemplate reads the site-wide po-jia master template. A
// never-saved setting, or one saved as an all-empty template by an earlier
// version, falls back to the bundled default corpus so the po-jia track is
// never silently empty. Accounts that should inject nothing switch back to
// the normal track instead of relying on an empty template.
func (s *SettingService) GetPromptPojiaTemplate(ctx context.Context) (AccountPojiaTemplate, error) {
	template, _, err := s.GetPromptPojiaTemplateWithSource(ctx)
	return template, err
}

// GetPromptPojiaTemplateWithSource reports whether the returned corpus is the
// bundled default (never saved) so the admin UI can label it as such.
func (s *SettingService) GetPromptPojiaTemplateWithSource(ctx context.Context) (AccountPojiaTemplate, bool, error) {
	if s == nil || s.settingRepo == nil {
		template, err := DefaultPromptPojiaTemplate()
		return template, true, err
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gatewayForwardingDBTimeout)
	defer cancel()
	raw, err := s.settingRepo.GetValue(dbCtx, SettingKeyPromptPojiaTemplate)
	if errors.Is(err, ErrSettingNotFound) {
		template, defaultErr := DefaultPromptPojiaTemplate()
		return template, true, defaultErr
	}
	if err != nil {
		return AccountPojiaTemplate{}, false, err
	}
	template, parseErr := ParseAccountPojiaTemplate(raw)
	if parseErr != nil {
		return template, false, parseErr
	}
	if AccountPojiaTemplateEmpty(template) {
		// Earlier versions stored an all-empty JSON body; treat it as unset.
		defaultTemplate, defaultErr := DefaultPromptPojiaTemplate()
		return defaultTemplate, true, defaultErr
	}
	return template, false, nil
}

// SavePromptPojiaTemplate validates and stores the master template. Saving
// applies to every po-jia account on its next request; account rows are not
// rewritten.
func (s *SettingService) SavePromptPojiaTemplate(ctx context.Context, template AccountPojiaTemplate) (AccountPojiaTemplate, error) {
	if s == nil || s.settingRepo == nil {
		return template, ErrPromptPojiaSettingsUnavailable
	}
	if err := ValidateAccountPojiaTemplate(template); err != nil {
		return template, err
	}
	raw, err := json.Marshal(template)
	if err != nil {
		return template, err
	}
	if err := s.settingRepo.Set(ctx, SettingKeyPromptPojiaTemplate, string(raw)); err != nil {
		return template, err
	}
	return template, nil
}
