package service

import (
	"context"
	"encoding/json"
	"errors"
)

// GetPromptPojiaTemplate reads the site-wide po-jia master template. A missing
// setting is a valid empty template, not an error; the gateway injects nothing
// but still strips stale fragments while the template stays empty.
func (s *SettingService) GetPromptPojiaTemplate(ctx context.Context) (AccountPojiaTemplate, error) {
	if s == nil || s.settingRepo == nil {
		return AccountPojiaTemplate{}, nil
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gatewayForwardingDBTimeout)
	defer cancel()
	raw, err := s.settingRepo.GetValue(dbCtx, SettingKeyPromptPojiaTemplate)
	if errors.Is(err, ErrSettingNotFound) {
		// A never-saved template is a valid empty corpus, not a failure.
		return AccountPojiaTemplate{}, nil
	}
	if err != nil {
		return AccountPojiaTemplate{}, err
	}
	return ParseAccountPojiaTemplate(raw)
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
