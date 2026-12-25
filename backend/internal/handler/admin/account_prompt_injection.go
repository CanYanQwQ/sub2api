package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const promptInjectionAccountLimit = 1000

// GetPromptInjection returns only the managed policy, never account credentials.
func (h *AccountHandler) GetPromptInjection(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	account, ok := h.promptInjectionAccount(c)
	if !ok {
		return
	}
	config, err := service.ParseAccountPromptInjectionConfig(account)
	if err != nil {
		response.InternalError(c, "Unable to read prompt injection configuration")
		return
	}
	response.Success(c, gin.H{"account_id": account.ID, "config": config})
}

// SavePromptInjection merges one extra key; unrelated settings and runtime state
// remain owned by their existing writers. Partial batch failures are explicit.
func (h *AccountHandler) SavePromptInjection(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var input struct {
		AccountIDs []int64                               `json:"account_ids"`
		Config     *service.AccountPromptInjectionConfig `json:"config"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		response.BadRequest(c, "Invalid prompt injection configuration")
		return
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) || input.Config == nil || len(input.AccountIDs) == 0 || len(input.AccountIDs) > promptInjectionAccountLimit {
		response.BadRequest(c, "Select 1 to 1000 accounts and provide a configuration")
		return
	}
	updates := map[string]any{service.AccountPromptInjectionExtraKey: input.Config}
	if err := service.ValidateAccountPromptInjectionExtra(updates); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	seen := make(map[int64]bool, len(input.AccountIDs))
	for _, id := range input.AccountIDs {
		if id <= 0 || seen[id] {
			response.BadRequest(c, "Account IDs must be positive and unique")
			return
		}
		seen[id] = true
	}
	accounts, err := h.adminService.GetAccountsByIDs(c.Request.Context(), input.AccountIDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	exists := make(map[int64]bool, len(accounts))
	for _, account := range accounts {
		if account != nil {
			exists[account.ID] = true
		}
	}
	result := service.BulkUpdateAccountsResult{
		SuccessIDs: []int64{}, FailedIDs: []int64{}, Results: []service.BulkUpdateAccountResult{},
	}
	for _, id := range input.AccountIDs {
		item := service.BulkUpdateAccountResult{AccountID: id}
		if !exists[id] {
			item.Error = "Account not found"
		} else if err := h.adminService.UpdateAccountExtra(c.Request.Context(), id, updates); err != nil {
			item.Error = "Unable to save prompt injection configuration"
		} else {
			item.Success = true
		}
		if item.Success {
			result.Success++
			result.SuccessIDs = append(result.SuccessIDs, id)
		} else {
			result.Failed++
			result.FailedIDs = append(result.FailedIDs, id)
		}
		result.Results = append(result.Results, item)
	}
	response.Success(c, result)
}

func (h *AccountHandler) promptInjectionAccount(c *gin.Context) (*service.Account, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return nil, false
	}
	account, err := h.adminService.GetAccount(c.Request.Context(), id)
	if err != nil || account == nil {
		response.NotFound(c, "Account not found")
		return nil, false
	}
	return account, true
}

type promptInjectionModel struct {
	ID      string   `json:"id"`
	Aliases []string `json:"aliases"`
}

// GetPromptInjectionModels discovers IDs without applying a new model mapping.
func (h *AccountHandler) GetPromptInjectionModels(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	account, ok := h.promptInjectionAccount(c)
	if !ok {
		return
	}
	models := make(map[string]map[string]bool)
	add := func(id, alias string) {
		id = strings.TrimSpace(id)
		if id == "" || strings.ContainsAny(id, "*?") {
			return
		}
		if models[id] == nil {
			models[id] = make(map[string]bool)
		}
		if alias != "" && alias != id {
			models[id][alias] = true
		}
	}
	for alias, target := range account.GetModelMapping() {
		if strings.ContainsAny(alias, "*?") {
			add(service.NormalizePromptInjectionUpstreamModelID(account, target), alias)
		} else {
			add(service.ResolveOpenAIAccountUpstreamModelForRequest(account, alias, false), alias)
		}
	}
	source := "configured"
	warnings := []string{}
	if h.accountTestService != nil {
		catalog, err := h.accountTestService.DiscoverPromptInjectionModels(c.Request.Context(), account)
		if err != nil {
			warnings = append(warnings, "Upstream model discovery is unavailable; configured models are shown. You can enter an exact upstream model ID manually.")
		} else if catalog != nil {
			if catalog.Skipped != "" {
				warnings = append(warnings, "The upstream model list was empty or incomplete; configured models are shown. You can enter an exact upstream model ID manually.")
			} else if catalog.DiscoverySource != "" {
				source = catalog.DiscoverySource
			}
			for _, id := range catalog.Models {
				add(service.NormalizePromptInjectionUpstreamModelID(account, id), id)
			}
			for _, warning := range catalog.Warnings {
				warnings = append(warnings, warning.Message)
			}
		}
	} else {
		warnings = append(warnings, "Upstream model discovery is unavailable; configured models are shown.")
	}
	entries := make([]promptInjectionModel, 0, len(models))
	for id, aliases := range models {
		entry := promptInjectionModel{ID: id, Aliases: []string{}}
		for alias := range aliases {
			entry.Aliases = append(entry.Aliases, alias)
		}
		sort.Strings(entry.Aliases)
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	response.Success(c, gin.H{"models": entries, "source": source, "warnings": warnings})
}
